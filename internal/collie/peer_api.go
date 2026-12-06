package collie

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type peerCtxKey struct{}

// peerRoutes registers two strictly separated route surfaces:
//  1. `/api/peer/*`: narrow peer-to-peer endpoints authenticated ONLY by
//     `peerAuth` (Bearer clp_... hash in `peers` table) or a 10-min one-time
//     invite code. Zero access to terminals, files, memory, workers, or settings.
//  2. `/api/super/peers*`: owner management & confirmed-send endpoints
//     protected by the standard `s.auth` middleware.
func (s *Server) peerRoutes(mux *http.ServeMux) {
	// Narrow peer-to-peer surface (isolated from s.auth).
	mux.HandleFunc("POST /api/peer/pair/accept", s.peerPairAccept)
	mux.Handle("POST /api/peer/pair/activate", s.peerAuth(s.peerPairActivate, peerAuthActivate))
	mux.Handle("GET /api/peer/ping", s.peerAuth(s.peerPing, peerAuthPing))
	mux.Handle("POST /api/peer/inbox", s.peerAuth(s.peerInbox, peerAuthInbox))
	mux.Handle("POST /api/peer/card", s.peerAuth(s.peerCard, peerAuthInbox))
	mux.Handle("POST /api/peer/revoke", s.peerAuth(s.peerRevokeInbound, peerAuthRevoke))
	mux.Handle("GET /api/peer/poll", s.peerAuth(s.peerPoll, peerAuthPoll))

	// Owner management surface (standard s.auth).
	api := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.auth(h)) }
	api("GET /api/super/peers", s.superPeersList)
	api("POST /api/super/peers/settings", s.superPeersSettings)
	api("POST /api/super/peers/invite", s.superPeersInvite)
	api("POST /api/super/peers/pair", s.superPeersPair)
	api("POST /api/super/peers/{id}/approve", s.superPeersApprove)
	api("POST /api/super/peers/{id}/reject", s.superPeersReject)
	api("PATCH /api/super/peers/{id}", s.superPeersUpdate)
	api("POST /api/super/peers/{id}/ping", s.superPeersPing)
	api("DELETE /api/super/peers/{id}", s.superPeersDelete)
	api("POST /api/super/peers/{id}/send", s.superPeersSend)
	api("GET /api/super/peers/{id}/messages", s.superPeersMessages)
	api("DELETE /api/super/peers/blocklist/{hub_id}", s.superPeersUnblock)
}

// peerAuth strictly validates `Authorization: Bearer clp_...` against the
// isolated SQLite `peers` table. It never reads cookies or query parameters,
// never grants access to any non-peer endpoint, and delays failed attempts.
func (s *Server) peerAuth(h http.HandlerFunc, scope peerAuthScope) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		pm := s.sup.peerManager()
		if pm == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer inbox unavailable"})
			return
		}
		hdr := r.Header.Get("Authorization")
		if !strings.HasPrefix(hdr, "Bearer ") {
			if authFailDelay > 0 {
				time.Sleep(authFailDelay)
			}
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}
		tok := strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
		res := pm.Authenticate(tok, scope)
		if res.statusCode != http.StatusOK {
			if res.statusCode == http.StatusUnauthorized && authFailDelay > 0 {
				time.Sleep(authFailDelay)
			}
			writeJSON(w, res.statusCode, map[string]any{"error": res.errMsg})
			return
		}
		ctx := context.WithValue(r.Context(), peerCtxKey{}, res.peer)
		h.ServeHTTP(w, r.WithContext(ctx))
	})
}

func peerFromCtx(r *http.Request) *Peer {
	p, _ := r.Context().Value(peerCtxKey{}).(*Peer)
	return p
}

// peerAddrs computes the reachable HTTP(S) base URLs to advertise in peer
// invites and handshakes, reusing lanAddresses() with loopback suppressed
// whenever non-loopback LAN/Tailscale or explicit -url addresses exist.
func (s *Server) peerAddrs(r *http.Request) []string {
	var raw []string
	for _, u := range s.publicURLs {
		if norm, ok := sanitizePeerURL(u); ok {
			raw = append(raw, norm)
		}
	}
	if s.port > 0 {
		detected := s.addresses(r)
		var nonLoop, loop []string
		for _, a := range detected {
			norm, ok := sanitizePeerURL(a)
			if !ok {
				continue
			}
			host := strings.TrimPrefix(strings.TrimPrefix(norm, "https://"), "http://")
			if isLoopbackHost(host) {
				loop = append(loop, norm)
			} else {
				nonLoop = append(nonLoop, norm)
			}
		}
		if len(raw) > 0 {
			onlyLoopbackExplicit := true
			for _, u := range raw {
				host := strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
				if !isLoopbackHost(host) {
					onlyLoopbackExplicit = false
					break
				}
			}
			if !onlyLoopbackExplicit {
				raw = append(raw, nonLoop...)
			}
		} else if len(nonLoop) > 0 {
			raw = append(raw, nonLoop...)
		} else {
			raw = append(raw, loop...)
		}
	} else if len(raw) == 0 && r != nil && r.Host != "" {
		scheme := "http://"
		if r.TLS != nil {
			scheme = "https://"
		}
		if norm, ok := sanitizePeerURL(scheme + r.Host); ok {
			raw = append(raw, norm)
		}
	}
	return selectPeerAddrs(raw, 4)
}

// ---------------------------------------------------------------- /api/peer/* handlers

func (s *Server) peerPairAccept(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer inbox unavailable"})
		return
	}
	var req peerPairAcceptReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, peerMaxReqBytes)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}
	resp, code, err := pm.AcceptPair(r.Context(), req, s.peerAddrs(r))
	if err != nil {
		if code == http.StatusUnauthorized && pairFailDelay > 0 {
			time.Sleep(pairFailDelay)
		}
		body := map[string]any{"ok": false, "error": err.Error()}
		if c := peerErrorCode(err); c != "" {
			body["code"] = c
		}
		writeJSON(w, code, body)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) peerPairActivate(w http.ResponseWriter, r *http.Request) {
	p := peerFromCtx(r)
	if p == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	var req peerPairActivateReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, peerMaxReqBytes)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}
	resp, code, err := s.sup.peerManager().ActivateOutgoingPeer(p, req, s.peerAddrs(r))
	if err != nil {
		writeJSON(w, code, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) peerPing(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	_, hubName, enabled := pm.Identity()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"hub_name":     hubName,
		"version":      version,
		"protocol_ver": peerProtocolVer,
		"paused":       !enabled,
		"avatar":       pm.localAssistantAvatar(),
	})
}

func (s *Server) peerInbox(w http.ResponseWriter, r *http.Request) {
	p := peerFromCtx(r)
	if p == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	var payload PeerInboxPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, peerMaxReqBytes)).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid or oversized JSON body (max 256 KB)"})
		return
	}
	resp, code := s.sup.peerManager().HandleInbound(p, payload)
	if code == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "15")
	}
	writeJSON(w, code, resp)
}

func (s *Server) peerRevokeInbound(w http.ResponseWriter, r *http.Request) {
	p := peerFromCtx(r)
	if p == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if len(strings.TrimSpace(string(raw))) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	if err := s.sup.peerManager().HandleRemoteRevoke(p, body.Reason); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------------------------------------------------------------- /api/super/peers* handlers

func (s *Server) superPeersList(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer manager not ready"})
		return
	}
	hubID, hubName, enabled := pm.Identity()
	peers, err := pm.ListViews()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	blocked, err := pm.ListBlocklist()
	if err != nil {
		blocked = []PeerBlockEntry{}
	}
	writeJSONETag(w, r, map[string]any{
		"hub_id":        hubID,
		"hub_name":      hubName,
		"hub_bio":       pm.HubBio(),
		"name_auto":     pm.NameAuto(),
		"hub_avatar":    pm.localAssistantAvatar(),
		"enabled":       enabled,
		"default_mode":  pm.DefaultMode(),
		"addrs":         s.peerAddrs(r),
		"peers":         peers,
		"blocklist":     blocked,
		"blocked_count": len(blocked),
		"summary":       pm.Summary(),
	})
}

func (s *Server) superPeersSettings(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer manager not ready"})
		return
	}
	var body struct {
		Enabled     *bool   `json:"enabled"`
		HubName     *string `json:"hub_name"`
		Bio         *string `json:"bio"`
		DefaultMode *string `json:"default_mode"`
		Mode        *string `json:"mode"`
	}
	if !decode(w, r, &body) {
		return
	}
	modePtr := body.DefaultMode
	if modePtr == nil {
		modePtr = body.Mode
	} else if body.Mode != nil && strings.TrimSpace(*body.Mode) != "" && !strings.EqualFold(strings.TrimSpace(*body.Mode), strings.TrimSpace(*body.DefaultMode)) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "default_mode 与 mode 字段冲突"})
		return
	}
	if modePtr != nil {
		raw := strings.TrimSpace(*modePtr)
		if raw == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "不支持的接待级别 \"\"（可选 notify | advise | propose）"})
			return
		}
		if _, ok := normalizePeerMode(raw); !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "不支持的接待级别 " + strconv.Quote(*modePtr) + "（可选 notify | advise | propose）"})
			return
		}
	}
	if body.Bio != nil {
		if err := validatePeerBioLength(*body.Bio); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	name, bio, enabled, mode, err := pm.UpdateSettingsFull(body.Enabled, body.HubName, modePtr, body.Bio)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	hubID, _, _ := pm.Identity()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"hub_id":       hubID,
		"hub_name":     name,
		"hub_bio":      bio,
		"name_auto":    pm.NameAuto(),
		"enabled":      enabled,
		"default_mode": mode,
		"summary":      pm.Summary(),
	})
}

func (s *Server) superPeersInvite(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer manager not ready"})
		return
	}
	var body struct {
		Mode  string `json:"mode"`
		Reset bool   `json:"reset"`
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
			return
		}
	}
	res, err := pm.CreateInviteWithReset(body.Mode, s.peerAddrs(r), body.Reset)
	if err != nil {
		writePeerErrorJSON(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// peerUpstreamHTTPStatus ensures remote peer errors forwarded to the local
// owner API never emit HTTP 401 Unauthorized, which the web client reserves
// for local hub session expiry.
func peerUpstreamHTTPStatus(code int) int {
	if code == http.StatusUnauthorized || code < 400 || code >= 600 {
		return http.StatusBadGateway
	}
	return code
}

// writePeerErrorJSON serializes a peer error, including its stable code when
// present, so the web UI can localize guidance (e.g. loopback-only cards).
func writePeerErrorJSON(w http.ResponseWriter, code int, err error) {
	body := map[string]any{"error": err.Error()}
	if c := peerErrorCode(err); c != "" {
		body["code"] = c
	}
	writeJSON(w, code, body)
}

func (s *Server) superPeersPair(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer manager not ready"})
		return
	}
	var body struct {
		InviteCode string `json:"invite_code"`
		Name       string `json:"name"`
		Mode       string `json:"mode"`
	}
	if !decode(w, r, &body) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	view, code, err := pm.PairWithInvite(ctx, body.InviteCode, body.Name, body.Mode, s.peerAddrs(r))
	if err != nil {
		writePeerErrorJSON(w, peerUpstreamHTTPStatus(code), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"peer":    view,
		"pending": view != nil && view.Status == "pending_outgoing",
	})
}

func (s *Server) superPeersApprove(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer manager not ready"})
		return
	}
	var body struct {
		Name string  `json:"name"`
		Mode string  `json:"mode"`
		Note *string `json:"note"`
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	view, code, err := pm.ApprovePeer(ctx, r.PathValue("id"), body.Name, body.Mode, body.Note, s.peerAddrs(r))
	if err != nil {
		writeJSON(w, peerUpstreamHTTPStatus(code), map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "peer": view})
}

func (s *Server) superPeersReject(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer manager not ready"})
		return
	}
	var body struct {
		Block bool `json:"block"`
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
			return
		}
	}
	block := body.Block || r.URL.Query().Get("block") == "1" || strings.EqualFold(r.URL.Query().Get("block"), "true")
	blocked, code, err := pm.RejectPeer(r.Context(), r.PathValue("id"), block)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "blocked": blocked})
}

func (s *Server) superPeersUpdate(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer manager not ready"})
		return
	}
	var body struct {
		Name   *string `json:"name"`
		Mode   *string `json:"mode"`
		Status *string `json:"status"`
		Note   *string `json:"note"`
	}
	if !decode(w, r, &body) {
		return
	}
	view, blocked, code, err := pm.UpdatePeer(r.Context(), r.PathValue("id"), body.Name, body.Mode, body.Status, body.Note)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "peer": view, "blocked": blocked})
}

func (s *Server) superPeersPing(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer manager not ready"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	res, code := pm.PingPeer(ctx, r.PathValue("id"))
	writeJSON(w, code, res)
}

func (s *Server) superPeersDelete(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer manager not ready"})
		return
	}
	block := r.URL.Query().Get("block") == "1" || strings.EqualFold(r.URL.Query().Get("block"), "true")
	blocked, code, err := pm.RevokePeer(r.Context(), r.PathValue("id"), block)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "blocked": blocked})
}

func (s *Server) superPeersSend(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer manager not ready"})
		return
	}
	var rawReq struct {
		TopicID       string       `json:"topic_id,omitempty"`
		Kind          string       `json:"kind,omitempty"`
		Subject       string       `json:"subject,omitempty"`
		Body          string       `json:"body"`
		InReplyTo     string       `json:"in_reply_to,omitempty"`
		Hop           int          `json:"hop,omitempty"`
		Confirm       confirmParam `json:"confirm"`
		ApprovalToken string       `json:"approval_token,omitempty"`
	}
	if !decode(w, r, &rawReq) {
		return
	}
	confirmed, tok := resolveConfirmToken(rawReq.Confirm, rawReq.ApprovalToken)
	req := PeerSendRequest{
		TopicID:       rawReq.TopicID,
		Kind:          rawReq.Kind,
		Subject:       rawReq.Subject,
		Body:          rawReq.Body,
		InReplyTo:     rawReq.InReplyTo,
		Hop:           rawReq.Hop,
		Confirm:       confirmed,
		ApprovalToken: tok,
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res, code, err := pm.SendToPeer(ctx, r.PathValue("id"), req, s.token)
	if err != nil {
		msg := s.sup.redactSecret(err.Error())
		resp := map[string]any{"error": msg}
		if ac := approvalErrCode(err); ac != "" {
			resp["code"] = ac
		}
		writeJSON(w, peerUpstreamHTTPStatus(code), resp)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) superPeersMessages(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer manager not ready"})
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	page, err := pm.ListPeerMessagesPage(r.PathValue("id"), PeerMessagesQuery{
		Limit:   limit,
		Before:  strings.TrimSpace(q.Get("before")),
		EntryID: strings.TrimSpace(q.Get("entry_id")),
		TopicID: strings.TrimSpace(q.Get("topic_id")),
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) superPeersUnblock(w http.ResponseWriter, r *http.Request) {
	pm := s.sup.peerManager()
	if pm == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "peer manager not ready"})
		return
	}
	removed, err := pm.UnblockHub(r.PathValue("hub_id"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if !removed {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "黑名单中未找到该 Hub"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
