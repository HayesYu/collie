package collie

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	approvalTokenPrefix = "apv_"

	approvalStatusPending = "pending"
	approvalStatusActive  = "active"
	approvalStatusUsed    = "used"
	approvalStatusRevoked = "revoked"

	approvalActionAny          = ""
	approvalActionFeishuReply  = "feishu_reply"
	approvalActionForgeComment = "forge_comment"
	approvalActionPeerSend     = "peer_send"

	// Opt-in server-side unattended external-send allowlists. Read solely from
	// Hub startup environment variables; empty by default (strict interactive
	// one-time approval tokens for every external send).
	autoApproveFeishuChatsEnv = "COLLIE_AUTO_APPROVE_FEISHU_CHATS"
	autoApprovePeersEnv       = "COLLIE_AUTO_APPROVE_PEERS"

	approvalPendingTTL   = 24 * time.Hour
	approvalActiveTTL    = 2 * time.Hour
	approvalRetainWindow = 7 * 24 * time.Hour
)

type approvalToken struct {
	Token         string    `json:"token"`
	EntryID       string    `json:"entry_id"`
	Thread        string    `json:"thread,omitempty"`
	Action        string    `json:"action,omitempty"`
	Target        string    `json:"target,omitempty"`
	PayloadSHA256 string    `json:"payload_sha256,omitempty"`
	Options       []string  `json:"options,omitempty"`
	ApproveOpts   []string  `json:"approve_opts,omitempty"`
	Status        string    `json:"status"`
	PickedOption  string    `json:"picked_option,omitempty"`
	TriggerID     string    `json:"trigger_id,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	ActivatedAt   time.Time `json:"activated_at,omitempty"`
	ExpiresAt     time.Time `json:"expires_at"`
	UsedAt        time.Time `json:"used_at,omitempty"`
	UsedAction    string    `json:"used_action,omitempty"`
	UsedTarget    string    `json:"used_target,omitempty"`
}

// approvalConsumeResult carries the verified, atomically consumed approval
// token metadata returned by POST /api/super/approvals/consume.
type approvalConsumeResult struct {
	Token         string    `json:"token"`
	Action        string    `json:"action"`
	Target        string    `json:"target"`
	PayloadSHA256 string    `json:"payload_sha256"`
	ConsumedAt    time.Time `json:"consumed_at"`
}

// ApprovalError carries a structured HTTP status and machine-readable code for
// deferred external-send approval token validation failures.
type ApprovalError struct {
	Code    string
	Status  int
	Message string
}

func (e *ApprovalError) Error() string { return e.Message }

func approvalHTTPStatus(err error) int {
	var ae *ApprovalError
	if errors.As(err, &ae) && ae.Status >= 400 {
		return ae.Status
	}
	return http.StatusForbidden
}

func approvalErrCode(err error) string {
	var ae *ApprovalError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

// confirmParam decodes JSON "confirm" as either a legacy boolean (true/false)
// or a direct approval token string ("apv_..."), preserving backward
// compatibility while allowing compact single-field payloads.
type confirmParam struct {
	Confirmed bool
	Token     string
}

func (c *confirmParam) UnmarshalJSON(b []byte) error {
	raw := strings.TrimSpace(string(b))
	if raw == "" || raw == "null" {
		*c = confirmParam{}
		return nil
	}
	var bv bool
	if err := json.Unmarshal(b, &bv); err == nil {
		c.Confirmed = bv
		c.Token = ""
		return nil
	}
	var sv string
	if err := json.Unmarshal(b, &sv); err == nil {
		s := strings.TrimSpace(sv)
		switch strings.ToLower(s) {
		case "", "false", "0", "no":
			c.Confirmed = false
			c.Token = ""
		case "true", "1", "yes":
			c.Confirmed = true
			c.Token = ""
		default:
			c.Confirmed = true
			c.Token = s
		}
		return nil
	}
	return fmt.Errorf("confirm must be boolean or approval token string")
}

func resolveConfirmToken(c confirmParam, explicitToken string) (confirmed bool, token string) {
	tok := strings.TrimSpace(explicitToken)
	if tok == "" {
		tok = strings.TrimSpace(c.Token)
	}
	return c.Confirmed || tok != "", tok
}

// confirmFlag implements flag.Value with IsBoolFlag() so CLI subcommands accept
// both legacy `--confirm <text>` (without consuming `<text>`) and upgraded
// `--confirm=<approval_token> <text>`.
type confirmFlag struct {
	confirmed bool
	token     string
}

func (f *confirmFlag) IsBoolFlag() bool { return true }

func (f *confirmFlag) String() string {
	if f.token != "" {
		return f.token
	}
	return strconv.FormatBool(f.confirmed)
}

func (f *confirmFlag) Set(v string) error {
	s := strings.TrimSpace(v)
	switch strings.ToLower(s) {
	case "", "true", "1", "yes":
		f.confirmed = true
	case "false", "0", "no":
		f.confirmed = false
		f.token = ""
	default:
		f.confirmed = true
		f.token = s
	}
	return nil
}

const (
	approvalTokenSelectCols = `token, entry_id, thread, action, target, payload_sha256, options_json, approve_opts, status, picked_option, trigger_id, created_at, activated_at, expires_at, used_at, used_action, used_target`

	supportedApprovalActionsDesc = "feishu_reply | forge_comment | peer_send | plugin:<id>:<verb>"
)

var approvalPluginActionRe = regexp.MustCompile(`^plugin:[a-z0-9][a-z0-9_-]{0,31}:[a-z0-9][a-z0-9_-]{0,31}$`)

func isValidApprovalPayloadSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func normalizeApprovalPayloadSHA256(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", true
	}
	if !isValidApprovalPayloadSHA256(s) {
		return "", false
	}
	return s, true
}

func normalizeApprovalAction(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "", "any", "external":
		return approvalActionAny, true
	case "feishu", "feishu_reply", "feishu-reply":
		return approvalActionFeishuReply, true
	case "forge", "forge_comment", "forge-comment":
		return approvalActionForgeComment, true
	case "peer", "peer_send", "peer-send":
		return approvalActionPeerSend, true
	default:
		if approvalPluginActionRe.MatchString(s) {
			return s, true
		}
		return "", false
	}
}

func newApprovalTokenString() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return approvalTokenPrefix + hex.EncodeToString(b[:])
}

func (sp *Super) ensureApprovalTokensLoadedLocked() {
	if sp.approvalTokens == nil {
		sp.approvalTokens = map[string]*approvalToken{}
	}
	if sp.approvalLoaded || sp.db == nil {
		sp.approvalLoaded = true
		return
	}
	sp.approvalLoaded = true
	cutoff := sp.now().Add(-approvalRetainWindow).Unix()
	rows, err := sp.db.Query(`SELECT `+approvalTokenSelectCols+` FROM approval_tokens WHERE created_at >= ?`, cutoff)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		rec := scanApprovalTokenRow(rows)
		if rec != nil && rec.Token != "" {
			sp.approvalTokens[rec.Token] = rec
		}
	}
}

type approvalScanner interface {
	Scan(dest ...any) error
}

func scanApprovalTokenRowErr(s approvalScanner) (*approvalToken, error) {
	var (
		rec                    approvalToken
		optsJSON, approveJSON  string
		createdAt, activatedAt int64
		expiresAt, usedAt      int64
	)
	if err := s.Scan(
		&rec.Token, &rec.EntryID, &rec.Thread, &rec.Action, &rec.Target, &rec.PayloadSHA256,
		&optsJSON, &approveJSON, &rec.Status, &rec.PickedOption, &rec.TriggerID,
		&createdAt, &activatedAt, &expiresAt, &usedAt, &rec.UsedAction, &rec.UsedTarget,
	); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(optsJSON), &rec.Options)
	_ = json.Unmarshal([]byte(approveJSON), &rec.ApproveOpts)
	if createdAt > 0 {
		rec.CreatedAt = time.Unix(createdAt, 0)
	}
	if activatedAt > 0 {
		rec.ActivatedAt = time.Unix(activatedAt, 0)
	}
	if expiresAt > 0 {
		rec.ExpiresAt = time.Unix(expiresAt, 0)
	}
	if usedAt > 0 {
		rec.UsedAt = time.Unix(usedAt, 0)
	}
	return &rec, nil
}

func scanApprovalTokenRow(s approvalScanner) *approvalToken {
	rec, _ := scanApprovalTokenRowErr(s)
	return rec
}

func (sp *Super) persistApprovalTokenLocked(rec *approvalToken) {
	if sp.db == nil || rec == nil || rec.Token == "" {
		return
	}
	optsJSON, _ := json.Marshal(rec.Options)
	approveJSON, _ := json.Marshal(rec.ApproveOpts)
	var activatedUnix, usedUnix int64
	if !rec.ActivatedAt.IsZero() {
		activatedUnix = rec.ActivatedAt.Unix()
	}
	if !rec.UsedAt.IsZero() {
		usedUnix = rec.UsedAt.Unix()
	}
	_, _ = sp.db.Exec(`
		INSERT INTO approval_tokens(
			token, entry_id, thread, action, target, payload_sha256, options_json, approve_opts,
			status, picked_option, trigger_id, created_at, activated_at, expires_at,
			used_at, used_action, used_target
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(token) DO UPDATE SET
			entry_id=excluded.entry_id,
			thread=excluded.thread,
			action=excluded.action,
			target=excluded.target,
			payload_sha256=excluded.payload_sha256,
			options_json=excluded.options_json,
			approve_opts=excluded.approve_opts,
			status=excluded.status,
			picked_option=excluded.picked_option,
			trigger_id=excluded.trigger_id,
			activated_at=excluded.activated_at,
			expires_at=excluded.expires_at,
			used_at=excluded.used_at,
			used_action=excluded.used_action,
			used_target=excluded.used_target
	`, rec.Token, rec.EntryID, rec.Thread, rec.Action, rec.Target, rec.PayloadSHA256, string(optsJSON), string(approveJSON),
		rec.Status, rec.PickedOption, rec.TriggerID, rec.CreatedAt.Unix(), activatedUnix, rec.ExpiresAt.Unix(),
		usedUnix, rec.UsedAction, rec.UsedTarget)
}

func (sp *Super) pruneApprovalTokensLocked(now time.Time) {
	cutoff := now.Add(-approvalRetainWindow)
	for tok, rec := range sp.approvalTokens {
		if rec == nil || (rec.Status != approvalStatusPending && rec.Status != approvalStatusActive && rec.CreatedAt.Before(cutoff)) {
			delete(sp.approvalTokens, tok)
		}
	}
	if sp.db != nil {
		_, _ = sp.db.Exec(`DELETE FROM approval_tokens WHERE status IN ('used','revoked') AND created_at < ?`, cutoff.Unix())
	}
}

func (sp *Super) lookupApprovalTokenLocked(token string) *approvalToken {
	sp.ensureApprovalTokensLoadedLocked()
	if rec, ok := sp.approvalTokens[token]; ok && rec != nil {
		return rec
	}
	if sp.db == nil {
		return nil
	}
	row := sp.db.QueryRow(`SELECT `+approvalTokenSelectCols+` FROM approval_tokens WHERE token = ?`, token)
	rec := scanApprovalTokenRow(row)
	if rec != nil {
		sp.approvalTokens[rec.Token] = rec
	}
	return rec
}

func (sp *Super) findApprovalByEntryLocked(entryID string) *approvalToken {
	if entryID == "" {
		return nil
	}
	sp.ensureApprovalTokensLoadedLocked()
	var best *approvalToken
	for _, rec := range sp.approvalTokens {
		if rec != nil && rec.EntryID == entryID {
			if best == nil || rec.CreatedAt.After(best.CreatedAt) {
				best = rec
			}
		}
	}
	if best != nil || sp.db == nil {
		return best
	}
	row := sp.db.QueryRow(`SELECT `+approvalTokenSelectCols+` FROM approval_tokens WHERE entry_id = ? ORDER BY created_at DESC LIMIT 1`, entryID)
	rec := scanApprovalTokenRow(row)
	if rec != nil {
		sp.approvalTokens[rec.Token] = rec
	}
	return rec
}

// issueApprovalTokenLocked mints a pending (non-usable) approval token bound to
// a Collie --opt entry. The token cannot be used until the human picks an
// approving option button on that card. Caller holds sp.mu.
func (sp *Super) issueApprovalTokenLocked(e *Entry, now time.Time) *approvalToken {
	if e == nil || e.ID == "" || len(e.Options) == 0 || len(e.SwitchOptions) > 0 {
		return nil
	}
	sp.ensureApprovalTokensLoadedLocked()
	if now.IsZero() {
		now = sp.now()
	}
	rec := &approvalToken{
		Token:     newApprovalTokenString(),
		EntryID:   e.ID,
		Thread:    normalizeThreadID(e.Thread),
		Options:   append([]string(nil), e.Options...),
		Status:    approvalStatusPending,
		CreatedAt: now,
		ExpiresAt: now.Add(approvalPendingTTL),
	}
	sp.approvalTokens[rec.Token] = rec
	sp.persistApprovalTokenLocked(rec)
	if len(sp.approvalTokens) > 512 {
		sp.pruneApprovalTokensLocked(now)
	}
	return rec
}

// SetApprovalScope optionally binds an issued pending --opt card token to a
// specific action (feishu_reply | forge_comment | peer_send | plugin:<id>:<verb>),
// target, and/or explicit subset of option labels (or 1-based option indices)
// that activate it.
func (sp *Super) SetApprovalScope(entryID, action, target string, approveOpts []string) error {
	return sp.SetApprovalScopeWithPayload(entryID, action, target, "", approveOpts)
}

// SetApprovalScopeWithPayload extends SetApprovalScope with an optional
// 64-char lowercase hex SHA-256 payload digest bound to the pending token.
func (sp *Super) SetApprovalScopeWithPayload(entryID, action, target, payloadSHA256 string, approveOpts []string) error {
	if sp == nil || strings.TrimSpace(entryID) == "" {
		return nil
	}
	normAction, ok := normalizeApprovalAction(action)
	if !ok {
		return fmt.Errorf("invalid approval_action %q (supported: %s)", action, supportedApprovalActionsDesc)
	}
	normPayload, ok := normalizeApprovalPayloadSHA256(payloadSHA256)
	if !ok {
		return fmt.Errorf("invalid approval_payload_sha256: must be 64 lowercase hex characters")
	}
	sp.mu.Lock()
	rec := sp.findApprovalByEntryLocked(strings.TrimSpace(entryID))
	if rec == nil || rec.Status != approvalStatusPending {
		sp.mu.Unlock()
		return nil
	}
	rec.Action = normAction
	rec.Target = strings.TrimSpace(target)
	rec.PayloadSHA256 = normPayload
	if len(approveOpts) > 0 {
		cleaned := make([]string, 0, len(approveOpts))
		for _, raw := range approveOpts {
			v := strings.TrimSpace(raw)
			if v == "" {
				continue
			}
			if idx, err := strconv.Atoi(v); err == nil && idx >= 1 && idx <= len(rec.Options) {
				v = rec.Options[idx-1]
			}
			cleaned = append(cleaned, v)
		}
		rec.ApproveOpts = cleaned
	}
	sp.persistApprovalTokenLocked(rec)
	scopeLabel := normAction
	if scopeLabel == "" && (strings.TrimSpace(action) != "" || rec.Target != "" || rec.PayloadSHA256 != "" || len(rec.ApproveOpts) > 0) {
		scopeLabel = "external"
	}
	entryMutated := false
	if scopeLabel != "" {
		if e := sp.entryByIDCachedLocked(rec.EntryID); e != nil && e.ApprovalAction != scopeLabel {
			e.ApprovalAction = scopeLabel
			sp.persistEntryMutationLocked(e)
			sp.changedLocked()
			entryMutated = true
		}
	}
	hasDB := sp.db != nil
	sp.mu.Unlock()
	if entryMutated && hasDB {
		sp.flush()
	}
	return nil
}

var (
	declineExactOptions = map[string]bool{
		"no": true, "cancel": true, "skip": true, "ignore": true, "dismiss": true,
		"reject": true, "decline": true, "abort": true, "close": true, "drop": true,
		"pass": true, "nevermind": true, "never mind": true, "not now": true, "later": true,
		"don't send": true, "do not send": true, "don't reply": true, "do not reply": true,
		"don't post": true, "do not post": true, "don't comment": true, "do not comment": true,
		"取消": true, "拒绝": true, "驳回": true, "忽略": true, "跳过": true, "放弃": true,
		"关闭": true, "算了": true, "不用": true, "不用了": true, "停止": true, "终止": true,
		"不发": true, "不发送": true, "不回": true, "不回复": true, "不评论": true,
		"先不发": true, "先不回": true, "先不发送": true, "先不回复": true, "先不评论": true,
		"暂不": true, "暂不发": true, "暂不回": true, "暂不处理": true, "暂不发送": true, "暂不回复": true,
		"别发": true, "不要发": true, "别回": true, "不要回": true,
	}
	declineLeadingENRe = regexp.MustCompile(`(?i)^(?:cancel|skip|ignore|dismiss|reject|decline|abort|don't\s+(?:send|reply|post|comment)|do\s+not\s+(?:send|reply|post|comment)|no\b)(?:[\s:：,，.。!！—\-]|$)`)
	declineLeadingZH   = []string{
		"先不发", "先不回", "先不发送", "先不回复", "先不评论",
		"暂不发", "暂不回", "暂不处理", "暂不发送", "暂不回复", "暂不评论",
		"不要发", "不要回", "别发", "别回", "不发送", "不回复", "不评论", "不发", "不回",
		"取消", "拒绝", "驳回", "忽略", "跳过", "放弃",
	}
	delegateDecisionExact = map[string]bool{
		"就决定交给你了": true, "交给你": true, "交给你了": true, "交给你吧": true,
		"交给你来定": true, "交给你决定": true, "交给你判断": true, "全权交给你": true,
		"你来定": true, "你看着办": true, "你来判断": true, "你来决定": true, "由你决定": true,
		"由你来定": true, "由你判断": true, "听你的": true, "都听你的": true, "随你": true,
		"your call": true, "you decide": true, "up to you": true, "your choice": true,
		"leave it to you": true,
	}
)

func isDelegateDecisionOption(label string) bool {
	s := strings.TrimSpace(stripMarkdownInline(label))
	if s == "" {
		return false
	}
	low := strings.ToLower(strings.TrimRight(s, ".。!！"))
	return delegateDecisionExact[low]
}

func (sp *Super) isCustomDelegateDecisionOptionLocked(label string) bool {
	if sp == nil || sp.st == nil {
		return false
	}
	custom := sp.st.Settings.delegateDecisionLabel()
	if custom == "" {
		return false
	}
	norm := func(raw string) string {
		s := strings.TrimSpace(stripMarkdownInline(raw))
		return strings.ToLower(strings.TrimRight(s, ".。!！"))
	}
	nLabel := norm(label)
	return nLabel != "" && nLabel == norm(custom)
}

func isDeclineApprovalOption(label string) bool {
	s := strings.TrimSpace(stripMarkdownInline(label))
	if s == "" {
		return true
	}
	low := strings.ToLower(strings.TrimRight(s, ".。!！"))
	if declineExactOptions[low] {
		return true
	}
	if declineLeadingENRe.MatchString(low) {
		return true
	}
	for _, p := range declineLeadingZH {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func optionMatchesApprovalList(pickedLabel string, allOpts, approveOpts []string) bool {
	picked := strings.TrimSpace(pickedLabel)
	if picked == "" {
		return false
	}
	for _, allowed := range approveOpts {
		a := strings.TrimSpace(allowed)
		if a == "" {
			continue
		}
		if strings.EqualFold(picked, a) {
			return true
		}
		if idx, err := strconv.Atoi(a); err == nil && idx >= 1 && idx <= len(allOpts) {
			if strings.EqualFold(picked, strings.TrimSpace(allOpts[idx-1])) {
				return true
			}
		}
	}
	return false
}

// activateApprovalOnPickLocked activates the pending approval token bound to
// entryID ONLY when the human clicks an approving --opt choice. Clicking a
// decline/non-matching option revokes the pending token instead. Caller holds sp.mu.
func (sp *Super) activateApprovalOnPickLocked(entryID, pickedLabel, triggerID string, now time.Time) (string, bool) {
	if sp == nil || entryID == "" {
		return "", false
	}
	rec := sp.findApprovalByEntryLocked(entryID)
	if rec == nil || rec.Status != approvalStatusPending {
		return "", false
	}
	if now.IsZero() {
		now = sp.now()
	}
	if !rec.ExpiresAt.IsZero() && now.After(rec.ExpiresAt) {
		rec.Status = approvalStatusRevoked
		sp.persistApprovalTokenLocked(rec)
		return "", false
	}
	approved := false
	if !isDelegateDecisionOption(pickedLabel) && !sp.isCustomDelegateDecisionOptionLocked(pickedLabel) {
		if len(rec.ApproveOpts) > 0 {
			approved = optionMatchesApprovalList(pickedLabel, rec.Options, rec.ApproveOpts)
		} else {
			inDeclaredOpts := len(rec.Options) == 0 || optionMatchesApprovalList(pickedLabel, rec.Options, rec.Options)
			approved = inDeclaredOpts && !isDeclineApprovalOption(pickedLabel)
		}
	}
	rec.PickedOption = strings.TrimSpace(pickedLabel)
	rec.TriggerID = strings.TrimSpace(triggerID)
	if !approved {
		rec.Status = approvalStatusRevoked
		sp.persistApprovalTokenLocked(rec)
		return "", false
	}
	rec.Status = approvalStatusActive
	rec.ActivatedAt = now
	rec.ExpiresAt = now.Add(approvalActiveTTL)
	sp.persistApprovalTokenLocked(rec)
	return rec.Token, true
}

// revokeApprovalForEntryLocked revokes any pending approval token bound to
// entryID (e.g. when the card is dismissed or superseded). Caller holds sp.mu.
func (sp *Super) revokeApprovalForEntryLocked(entryID string) {
	if sp == nil || entryID == "" {
		return
	}
	rec := sp.findApprovalByEntryLocked(entryID)
	if rec == nil || rec.Status != approvalStatusPending {
		return
	}
	rec.Status = approvalStatusRevoked
	sp.persistApprovalTokenLocked(rec)
}

func (sp *Super) validateApprovalTokenLocked(rawToken, action, target string, now time.Time) (*approvalToken, error) {
	tok := strings.TrimSpace(rawToken)
	if tok == "" {
		return nil, &ApprovalError{
			Code:    "approval_required",
			Status:  http.StatusForbidden,
			Message: "外发操作缺少有效审批令牌（approval_token）：请先用 `collie reply --opt \"确认发送\" --opt \"取消\"` 呈报草稿，待人类点选确认后，使用触发事件中的 `--confirm=<token>` 或 `--approval-token <token>` 执行",
		}
	}
	rec := sp.lookupApprovalTokenLocked(tok)
	if rec == nil {
		return nil, &ApprovalError{
			Code:    "approval_invalid",
			Status:  http.StatusForbidden,
			Message: "审批令牌无效或不存在，请先通过 `--opt` 卡片呈报草稿并由人类点选确认",
		}
	}
	switch rec.Status {
	case approvalStatusPending:
		return nil, &ApprovalError{
			Code:    "approval_pending",
			Status:  http.StatusForbidden,
			Message: "审批令牌尚未激活：必须先由人类点选对应 `--opt` 选项触发确认事件后才能执行外发",
		}
	case approvalStatusRevoked:
		return nil, &ApprovalError{
			Code:    "approval_revoked",
			Status:  http.StatusForbidden,
			Message: "审批令牌已失效（对应选项已取消、被拒绝、已关闭或已被新卡片顶替），请重新呈报草稿确认",
		}
	case approvalStatusUsed:
		return nil, &ApprovalError{
			Code:    "approval_used",
			Status:  http.StatusForbidden,
			Message: "审批令牌已被使用（单次有效，不可重复复用），如需再次外发请重新请人类确认",
		}
	case approvalStatusActive:
		if !rec.ExpiresAt.IsZero() && now.After(rec.ExpiresAt) {
			return nil, &ApprovalError{
				Code:    "approval_expired",
				Status:  http.StatusForbidden,
				Message: "审批令牌已过期，请重新通过 `--opt` 卡片呈报草稿请人类确认",
			}
		}
	default:
		return nil, &ApprovalError{
			Code:    "approval_invalid",
			Status:  http.StatusForbidden,
			Message: "审批令牌状态异常，已拒绝外发",
		}
	}
	if rec.Action != "" && action != "" && rec.Action != action {
		return nil, &ApprovalError{
			Code:    "approval_scope_mismatch",
			Status:  http.StatusForbidden,
			Message: fmt.Sprintf("审批令牌仅限 %s 操作，不能用于 %s", rec.Action, action),
		}
	}
	if rec.Target != "" && target != "" && !strings.EqualFold(strings.TrimSpace(rec.Target), strings.TrimSpace(target)) {
		return nil, &ApprovalError{
			Code:    "approval_target_mismatch",
			Status:  http.StatusForbidden,
			Message: fmt.Sprintf("审批令牌绑定的目标（%s）与当前外发目标（%s）不一致", rec.Target, target),
		}
	}
	if rec.PayloadSHA256 != "" {
		return nil, &ApprovalError{
			Code:    "approval_payload_mismatch",
			Status:  http.StatusForbidden,
			Message: "审批令牌绑定了正文哈希（payload_sha256），无法跳过正文校验执行外发",
		}
	}
	return rec, nil
}

// validateApprovalToken checks whether rawToken is an active, unexpired,
// scope-matching approval token without consuming it yet (used before pre-flight
// parameter validation).
func (sp *Super) validateApprovalToken(rawToken, action, target string) error {
	if sp == nil {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	_, err := sp.validateApprovalTokenLocked(rawToken, action, target, sp.now())
	return err
}

// consumeApprovalToken atomically validates and marks rawToken as used so each
// human-approved token can authorize at most one external write operation.
func (sp *Super) consumeApprovalToken(rawToken, action, target string) error {
	if sp == nil {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	now := sp.now()
	rec, err := sp.validateApprovalTokenLocked(rawToken, action, target, now)
	if err != nil {
		return err
	}
	usedTarget := strings.TrimSpace(target)
	if sp.db != nil {
		nowUnix := now.Unix()
		tx, err := sp.db.Begin()
		if err != nil {
			return fmt.Errorf("begin approval consume tx: %w", err)
		}
		defer tx.Rollback()
		res, err := tx.Exec(`
			UPDATE approval_tokens
			SET status = ?, used_at = ?, used_action = ?, used_target = ?
			WHERE token = ? AND status = ? AND (expires_at = 0 OR expires_at >= ?)
		`, approvalStatusUsed, nowUnix, action, usedTarget, rec.Token, approvalStatusActive, nowUnix)
		if err != nil {
			return fmt.Errorf("consume approval token: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("check approval consume rows: %w", err)
		}
		if n != 1 {
			delete(sp.approvalTokens, rec.Token)
			return &ApprovalError{
				Code:    "approval_used",
				Status:  http.StatusForbidden,
				Message: "审批令牌已被使用（单次有效，不可重复复用），如需再次外发请重新请人类确认",
			}
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit approval consume tx: %w", err)
		}
	}
	rec.Status = approvalStatusUsed
	rec.UsedAt = now
	rec.UsedAction = action
	rec.UsedTarget = usedTarget
	return nil
}

func validateStrictApprovalRecord(rec *approvalToken, action, target, payloadSHA string, now time.Time) error {
	if rec == nil {
		return &ApprovalError{
			Code:    "not_found",
			Status:  http.StatusForbidden,
			Message: "approval token not found",
		}
	}
	switch rec.Status {
	case approvalStatusPending:
		if !rec.ExpiresAt.IsZero() && now.After(rec.ExpiresAt) {
			return &ApprovalError{
				Code:    "expired",
				Status:  http.StatusForbidden,
				Message: "approval token has expired",
			}
		}
		return &ApprovalError{
			Code:    "pending",
			Status:  http.StatusForbidden,
			Message: "approval token is pending human confirmation",
		}
	case approvalStatusUsed:
		return &ApprovalError{
			Code:    "already_used",
			Status:  http.StatusConflict,
			Message: "approval token has already been used",
		}
	case approvalStatusRevoked:
		return &ApprovalError{
			Code:    "revoked",
			Status:  http.StatusForbidden,
			Message: "approval token has been revoked",
		}
	case approvalStatusActive:
		if !rec.ExpiresAt.IsZero() && now.After(rec.ExpiresAt) {
			return &ApprovalError{
				Code:    "expired",
				Status:  http.StatusForbidden,
				Message: "approval token has expired",
			}
		}
	default:
		return &ApprovalError{
			Code:    "not_found",
			Status:  http.StatusForbidden,
			Message: "approval token not found",
		}
	}
	if rec.Action == "" || rec.Action != action {
		return &ApprovalError{
			Code:    "action_mismatch",
			Status:  http.StatusForbidden,
			Message: fmt.Sprintf("approval token action %q does not match requested action %q", rec.Action, action),
		}
	}
	if rec.Target != "" && target != rec.Target {
		return &ApprovalError{
			Code:    "target_mismatch",
			Status:  http.StatusForbidden,
			Message: "approval token target does not match requested target",
		}
	}
	if rec.PayloadSHA256 != "" {
		if payloadSHA == "" || subtle.ConstantTimeCompare([]byte(rec.PayloadSHA256), []byte(payloadSHA)) != 1 {
			return &ApprovalError{
				Code:    "payload_mismatch",
				Status:  http.StatusForbidden,
				Message: "approval token payload_sha256 does not match requested payload_sha256",
			}
		}
	} else if payloadSHA != "" && !isValidApprovalPayloadSHA256(payloadSHA) {
		return &ApprovalError{
			Code:    "invalid_request",
			Status:  http.StatusBadRequest,
			Message: "invalid payload_sha256: must be 64 lowercase hex characters",
		}
	}
	return nil
}

// consumeApprovalTokenStrict verifies and atomically consumes an activated
// approval token in a single SQLite transaction (UPDATE ... WHERE token=? AND
// status='active' with RowsAffected == 1), returning structured errors for
// external plugins via POST /api/super/approvals/consume.
func (sp *Super) consumeApprovalTokenStrict(rawToken, rawAction, rawTarget, rawPayloadSHA256 string) (*approvalConsumeResult, error) {
	tok := strings.TrimSpace(rawToken)
	if tok == "" {
		return nil, &ApprovalError{
			Code:    "invalid_request",
			Status:  http.StatusBadRequest,
			Message: "token is required",
		}
	}
	action := strings.TrimSpace(rawAction)
	if action == "" {
		return nil, &ApprovalError{
			Code:    "invalid_request",
			Status:  http.StatusBadRequest,
			Message: "action is required",
		}
	}
	target := strings.TrimSpace(rawTarget)
	payloadSHA := strings.TrimSpace(rawPayloadSHA256)
	if sp == nil {
		return nil, &ApprovalError{
			Code:    "service_unavailable",
			Status:  http.StatusServiceUnavailable,
			Message: "approval store not ready",
		}
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()
	now := sp.now()
	nowUnix := now.Unix()
	consumedAt := time.Unix(nowUnix, 0).UTC()

	if sp.db != nil {
		sp.ensureApprovalTokensLoadedLocked()
		tx, err := sp.db.Begin()
		if err != nil {
			return nil, &ApprovalError{
				Code:    "internal_error",
				Status:  http.StatusInternalServerError,
				Message: "failed to begin approval consume transaction",
			}
		}
		defer tx.Rollback()

		row := tx.QueryRow(`SELECT `+approvalTokenSelectCols+` FROM approval_tokens WHERE token = ?`, tok)
		rec, err := scanApprovalTokenRowErr(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				rec = nil
			} else {
				return nil, &ApprovalError{
					Code:    "internal_error",
					Status:  http.StatusInternalServerError,
					Message: "failed to read approval token",
				}
			}
		}
		if err := validateStrictApprovalRecord(rec, action, target, payloadSHA, now); err != nil {
			return nil, err
		}
		res, err := tx.Exec(`
			UPDATE approval_tokens
			SET status = ?, used_at = ?, used_action = ?, used_target = ?
			WHERE token = ? AND status = ? AND (expires_at = 0 OR expires_at >= ?)
		`, approvalStatusUsed, nowUnix, action, target, rec.Token, approvalStatusActive, nowUnix)
		if err != nil {
			return nil, &ApprovalError{
				Code:    "internal_error",
				Status:  http.StatusInternalServerError,
				Message: "failed to consume approval token",
			}
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, &ApprovalError{
				Code:    "internal_error",
				Status:  http.StatusInternalServerError,
				Message: "failed to verify approval token consumption",
			}
		}
		if n != 1 {
			delete(sp.approvalTokens, rec.Token)
			return nil, &ApprovalError{
				Code:    "already_used",
				Status:  http.StatusConflict,
				Message: "approval token has already been used",
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, &ApprovalError{
				Code:    "internal_error",
				Status:  http.StatusInternalServerError,
				Message: "failed to commit approval token consumption",
			}
		}
		rec.Status = approvalStatusUsed
		rec.UsedAt = consumedAt
		rec.UsedAction = action
		rec.UsedTarget = target
		sp.approvalTokens[rec.Token] = rec
		return &approvalConsumeResult{
			Token:         rec.Token,
			Action:        rec.Action,
			Target:        rec.Target,
			PayloadSHA256: rec.PayloadSHA256,
			ConsumedAt:    consumedAt,
		}, nil
	}

	// Pure in-memory fallback when Super runs without SQLite.
	rec := sp.lookupApprovalTokenLocked(tok)
	if err := validateStrictApprovalRecord(rec, action, target, payloadSHA, now); err != nil {
		return nil, err
	}
	rec.Status = approvalStatusUsed
	rec.UsedAt = consumedAt
	rec.UsedAction = action
	rec.UsedTarget = target
	return &approvalConsumeResult{
		Token:         rec.Token,
		Action:        rec.Action,
		Target:        rec.Target,
		PayloadSHA256: rec.PayloadSHA256,
		ConsumedAt:    consumedAt,
	}, nil
}

// approvalStatusForEntry returns the latest approval token record associated
// with entryID (primarily for diagnostics and unit tests).
func (sp *Super) approvalStatusForEntry(entryID string) (approvalToken, bool) {
	if sp == nil || entryID == "" {
		return approvalToken{}, false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	rec := sp.findApprovalByEntryLocked(entryID)
	if rec == nil {
		return approvalToken{}, false
	}
	cp := *rec
	cp.Options = append([]string(nil), rec.Options...)
	cp.ApproveOpts = append([]string(nil), rec.ApproveOpts...)
	return cp, true
}

// unattendedApprovalAllowlist holds opt-in server-side allowlists loaded solely
// from Hub startup environment variables. When empty (the default), every
// external send strictly requires an interactive one-time approval token.
type unattendedApprovalAllowlist struct {
	feishuChats map[string]struct{}
	peers       []string
}

func parseAutoApproveList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	seen := map[string]struct{}{}
	for _, part := range strings.Split(raw, ",") {
		v := strings.TrimSpace(part)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func loadAutoApproveAllowlistFromEnv() *unattendedApprovalAllowlist {
	al := &unattendedApprovalAllowlist{}
	if chats := parseAutoApproveList(os.Getenv(autoApproveFeishuChatsEnv)); len(chats) > 0 {
		al.feishuChats = make(map[string]struct{}, len(chats))
		for _, c := range chats {
			al.feishuChats[c] = struct{}{}
		}
	}
	al.peers = parseAutoApproveList(os.Getenv(autoApprovePeersEnv))
	return al
}

func (a *unattendedApprovalAllowlist) matchFeishuChat(chatID string) bool {
	if a == nil || len(a.feishuChats) == 0 {
		return false
	}
	id := strings.TrimSpace(chatID)
	if id == "" {
		return false
	}
	_, ok := a.feishuChats[id]
	return ok
}

func (a *unattendedApprovalAllowlist) matchPeer(id string, p *Peer) bool {
	if a == nil || len(a.peers) == 0 {
		return false
	}
	var candidates [3]string
	n := 0
	if v := strings.TrimSpace(id); v != "" {
		candidates[n] = v
		n++
	}
	if p != nil {
		if v := strings.TrimSpace(p.ID); v != "" {
			candidates[n] = v
			n++
		}
		if v := strings.TrimSpace(p.Name); v != "" {
			candidates[n] = v
			n++
		}
	}
	if n == 0 {
		return false
	}
	for _, allow := range a.peers {
		for i := 0; i < n; i++ {
			if strings.EqualFold(allow, candidates[i]) {
				return true
			}
		}
	}
	return false
}

func (sp *Super) autoApproveAllowlist() *unattendedApprovalAllowlist {
	if sp != nil && sp.autoApprove != nil {
		return sp.autoApprove
	}
	return loadAutoApproveAllowlistFromEnv()
}

func (sp *Super) isFeishuChatAutoApproved(chatID string) bool {
	return sp.autoApproveAllowlist().matchFeishuChat(chatID)
}

func (sp *Super) isPeerAutoApproved(id string, p *Peer) bool {
	return sp.autoApproveAllowlist().matchPeer(id, p)
}
