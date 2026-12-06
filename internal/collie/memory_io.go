package collie

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Memory export / import limits and safety guards.
const (
	memoryMaxUploadBytes       = 20 << 20 // 20 MiB max .zip upload size
	memoryMaxUncompressedBytes = 50 << 20 // 50 MiB max total extracted bytes
	memoryMaxSingleFileBytes   = 5 << 20  // 5 MiB max per .md file
	memoryMaxFiles             = 2000     // max entries allowed in a .zip archive
	memoryPeerBundleFile       = "peers-config.json"
	memoryPeerBundleVersion    = 1
	memoryMaxPeerBundleBytes   = 1 << 20 // 1 MiB max peers-config.json
)

// MemoryImportResult summarizes a completed memory import.
type MemoryImportResult struct {
	OK            bool   `json:"ok"`
	Mode          string `json:"mode"`
	Imported      int    `json:"imported"`
	PeersImported int    `json:"peers_imported,omitempty"`
	Backup        string `json:"backup"`
}

// PeerBackupBundle captures peer identity, paired pals, outbound peer tokens,
// and blocklist entries inside memory export archives so reinstall/migration
// preserves active pal links without leaking unrelated hub secrets.
type PeerBackupBundle struct {
	SchemaVersion int                   `json:"schema_version"`
	HubID         string                `json:"hub_id"`
	HubName       string                `json:"hub_name,omitempty"`
	HubNameConf   bool                  `json:"hub_name_confirmed,omitempty"`
	HubBio        string                `json:"hub_bio,omitempty"`
	Enabled       bool                  `json:"enabled"`
	CardSecret    string                `json:"card_secret,omitempty"`
	CardMode      string                `json:"card_mode,omitempty"`
	Peers         []PeerBackupRecord    `json:"peers,omitempty"`
	Blocklist     []PeerBlocklistBackup `json:"blocklist,omitempty"`
}

type PeerBackupRecord struct {
	ID            string   `json:"id"`
	HubID         string   `json:"hub_id"`
	Name          string   `json:"name"`
	Note          string   `json:"note,omitempty"`
	Avatar        string   `json:"avatar,omitempty"`
	Addrs         []string `json:"addrs,omitempty"`
	Mode          string   `json:"mode"`
	Status        string   `json:"status"`
	LinkMode      string   `json:"link_mode,omitempty"`
	InboundHash   string   `json:"inbound_hash,omitempty"`
	OutboundToken string   `json:"outbound_token,omitempty"`
	ProtocolVer   int      `json:"protocol_ver,omitempty"`
	CreatedAt     int64    `json:"created_at,omitempty"`
	UpdatedAt     int64    `json:"updated_at,omitempty"`
}

type PeerBlocklistBackup struct {
	HubID     string `json:"hub_id"`
	Name      string `json:"name,omitempty"`
	BlockedAt int64  `json:"blocked_at,omitempty"`
	TokenHash string `json:"token_hash,omitempty"`
}

type memoryIOError struct {
	status int
	msg    string
}

func (e *memoryIOError) Error() string { return e.msg }

func memoryExportFilename(now time.Time) string {
	return "collie-memory-" + now.Format("20060102-150405") + ".zip"
}

func isHiddenOrTempName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~") || strings.HasPrefix(name, "#") {
		return true
	}
	low := strings.ToLower(name)
	for _, suf := range []string{"~", ".tmp", ".temp", ".swp", ".swo", ".bak", ".part", ".orig"} {
		if strings.HasSuffix(low, suf) {
			return true
		}
	}
	return false
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// exportMemoryZip packs valid .md files under memDir into w as a standard ZIP.
// Symlinks, hidden paths, non-regular files and temporary files are skipped.
func exportMemoryZip(memDir string, w io.Writer) (int, error) {
	files, _, err := exportMemoryZipWithPeers(memDir, nil, nil, w)
	return files, err
}

func exportPeerBackupBundle(db *sql.DB, secrets *SecretStore) (*PeerBackupBundle, error) {
	if db == nil {
		return nil, nil
	}
	b := &PeerBackupBundle{
		SchemaVersion: memoryPeerBundleVersion,
		Enabled:       true,
		CardMode:      "advise",
	}
	kvStr := func(k string) (string, bool) {
		var v string
		if err := db.QueryRow(`SELECT v FROM kv WHERE k = ?`, k).Scan(&v); err != nil {
			return "", false
		}
		return strings.TrimSpace(v), true
	}
	if v, ok := kvStr("hub_id"); ok {
		b.HubID = v
	}
	if v, ok := kvStr("peer_hub_name"); ok && v != "" {
		b.HubName = v
	}
	if v, ok := kvStr("peer_hub_name_confirmed"); ok {
		b.HubNameConf = v == "1" || strings.EqualFold(v, "true")
	}
	if v, ok := kvStr("peer_hub_bio"); ok {
		b.HubBio = normalizePeerBio(v)
	}
	if v, ok := kvStr("peer_enabled"); ok {
		b.Enabled = v != "0" && !strings.EqualFold(v, "false")
	}
	if v, ok := kvStr("peer_card_secret"); ok {
		b.CardSecret = v
	}
	if v, ok := kvStr("peer_card_mode"); ok {
		if norm, valid := normalizePeerMode(v); valid {
			b.CardMode = norm
		}
	}

	rows, err := db.Query(`SELECT id, hub_id, name, note, avatar, addrs, mode, status, link_mode, inbound_hash, protocol_ver, created_at, updated_at FROM peers ORDER BY created_at ASC, id ASC`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var rec PeerBackupRecord
			var addrsRaw string
			if err := rows.Scan(&rec.ID, &rec.HubID, &rec.Name, &rec.Note, &rec.Avatar, &addrsRaw, &rec.Mode, &rec.Status, &rec.LinkMode, &rec.InboundHash, &rec.ProtocolVer, &rec.CreatedAt, &rec.UpdatedAt); err != nil {
				return nil, err
			}
			_ = json.Unmarshal([]byte(addrsRaw), &rec.Addrs)
			if secrets != nil {
				rec.OutboundToken = strings.TrimSpace(secrets.GetKey("peer:"+rec.ID, "outbound_token"))
			}
			b.Peers = append(b.Peers, rec)
		}
	}

	blRows, err := db.Query(`SELECT hub_id, name, blocked_at, token_hash FROM peer_blocklist ORDER BY blocked_at ASC, hub_id ASC`)
	if err == nil {
		defer blRows.Close()
		for blRows.Next() {
			var bl PeerBlocklistBackup
			if err := blRows.Scan(&bl.HubID, &bl.Name, &bl.BlockedAt, &bl.TokenHash); err != nil {
				return nil, err
			}
			b.Blocklist = append(b.Blocklist, bl)
		}
	}

	// Only bundle peers-config.json when the hub actually has peers, blocklist
	// entries, or user-customized peer profile settings so fresh/peerless hubs
	// emit pure .md archives.
	if len(b.Peers) == 0 && len(b.Blocklist) == 0 && !b.HubNameConf && b.HubBio == "" {
		return nil, nil
	}
	if b.HubID == "" {
		return nil, nil
	}
	return b, nil
}

func exportMemoryZipWithPeers(memDir string, db *sql.DB, secrets *SecretStore, w io.Writer) (int, int, error) {
	zw := zip.NewWriter(w)
	type item struct {
		abs string
		rel string
		mod time.Time
	}
	var items []item

	fi, err := os.Lstat(memDir)
	if err != nil {
		if !os.IsNotExist(err) {
			zw.Close()
			return 0, 0, err
		}
	} else {
		if fi.Mode()&os.ModeSymlink != 0 {
			zw.Close()
			return 0, 0, &memoryIOError{status: 400, msg: "memory 目录不能是软链接"}
		}
		if !fi.IsDir() {
			zw.Close()
			return 0, 0, &memoryIOError{status: 400, msg: "memory 路径不是目录"}
		}

		err = filepath.WalkDir(memDir, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if os.IsNotExist(walkErr) {
					return nil
				}
				return walkErr
			}
			if p == memDir {
				return nil
			}
			name := d.Name()
			// Never follow or pack symlinks (file or dir).
			if d.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			if d.IsDir() {
				if isHiddenOrTempName(name) {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			if isHiddenOrTempName(name) || !strings.HasSuffix(name, ".md") {
				return nil
			}
			lfi, err := os.Lstat(p)
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if !lfi.Mode().IsRegular() {
				return nil
			}
			rel, err := filepath.Rel(memDir, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			for _, seg := range strings.Split(rel, "/") {
				if seg == "" || seg == "." || seg == ".." || isHiddenOrTempName(seg) {
					return nil
				}
			}
			items = append(items, item{abs: p, rel: rel, mod: lfi.ModTime()})
			return nil
		})
		if err != nil {
			zw.Close()
			return 0, 0, err
		}
	}

	sort.Slice(items, func(i, j int) bool { return items[i].rel < items[j].rel })

	for _, it := range items {
		f, err := os.Open(it.abs)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			zw.Close()
			return 0, 0, err
		}
		st, statErr := f.Stat()
		if statErr != nil || !st.Mode().IsRegular() {
			f.Close()
			continue
		}
		fh := &zip.FileHeader{
			Name:     it.rel,
			Method:   zip.Deflate,
			Modified: it.mod,
		}
		fh.SetMode(0o600)
		ew, err := zw.CreateHeader(fh)
		if err != nil {
			f.Close()
			zw.Close()
			return 0, 0, err
		}
		if _, err := io.Copy(ew, f); err != nil {
			f.Close()
			zw.Close()
			return 0, 0, err
		}
		f.Close()
	}

	peerCount := 0
	if bundle, berr := exportPeerBackupBundle(db, secrets); berr != nil {
		zw.Close()
		return 0, 0, berr
	} else if bundle != nil {
		raw, merr := json.MarshalIndent(bundle, "", "  ")
		if merr != nil {
			zw.Close()
			return 0, 0, merr
		}
		fh := &zip.FileHeader{
			Name:     memoryPeerBundleFile,
			Method:   zip.Deflate,
			Modified: time.Now(),
		}
		fh.SetMode(0o600)
		ew, err := zw.CreateHeader(fh)
		if err != nil {
			zw.Close()
			return 0, 0, err
		}
		if _, err := ew.Write(raw); err != nil {
			zw.Close()
			return 0, 0, err
		}
		peerCount = len(bundle.Peers)
	}

	if err := zw.Close(); err != nil {
		return 0, 0, err
	}
	return len(items), peerCount, nil
}

// exportMemoryToFile packs routerDir/memory/ into dstPath atomically.
func exportMemoryToFile(routerDir, dstPath string) (int, error) {
	files, _, err := exportMemoryToFileWithPeers(routerDir, nil, nil, dstPath)
	return files, err
}

func exportMemoryToFileWithPeers(routerDir string, db *sql.DB, secrets *SecretStore, dstPath string) (int, int, error) {
	memDir := filepath.Join(routerDir, "memory")
	var buf bytes.Buffer
	count, peerCount, err := exportMemoryZipWithPeers(memDir, db, secrets, &buf)
	if err != nil {
		return 0, 0, err
	}
	parent := filepath.Dir(dstPath)
	if parent != "" && parent != "." {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return 0, 0, err
		}
	}
	tmp, err := os.CreateTemp(parent, ".collie-mem-export-*.tmp")
	if err != nil {
		return 0, 0, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return 0, 0, err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return 0, 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, 0, err
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		return 0, 0, err
	}
	cleanup = false
	return count, peerCount, nil
}

type memoryZipEntry struct {
	rel  string
	data []byte
	mod  time.Time
}

func hasControlOrSpace(s string) bool {
	for _, r := range s {
		if r <= 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func isValidPeerBackupID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
		if !ok {
			return false
		}
	}
	return true
}

func parsePeerBackupBundle(raw []byte) (*PeerBackupBundle, error) {
	if len(raw) == 0 || len(raw) > memoryMaxPeerBundleBytes {
		return nil, &memoryIOError{status: 400, msg: "peers-config.json 大小非法"}
	}
	var b PeerBackupBundle
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, &memoryIOError{status: 400, msg: "peers-config.json 格式非法"}
	}
	if b.SchemaVersion != memoryPeerBundleVersion {
		return nil, &memoryIOError{status: 400, msg: fmt.Sprintf("不支持的 peers-config.json 版本：%d", b.SchemaVersion)}
	}
	b.HubID = strings.TrimSpace(b.HubID)
	if b.HubID == "" || len(b.HubID) > 128 || hasControlOrSpace(b.HubID) {
		return nil, &memoryIOError{status: 400, msg: "peers-config.json 中的 hub_id 非法"}
	}
	b.CardSecret = strings.TrimSpace(b.CardSecret)
	if len(b.CardSecret) > 256 || hasControlOrSpace(b.CardSecret) {
		return nil, &memoryIOError{status: 400, msg: "peers-config.json 中的 card_secret 非法"}
	}
	b.HubName = normalizeOneLineText(b.HubName, 80)
	b.HubBio = normalizePeerBio(b.HubBio)
	if b.CardMode == "" {
		b.CardMode = "advise"
	} else if norm, ok := normalizePeerMode(b.CardMode); ok {
		b.CardMode = norm
	} else {
		return nil, &memoryIOError{status: 400, msg: "peers-config.json 中的 card_mode 非法"}
	}
	if len(b.Peers) > 500 || len(b.Blocklist) > 1000 {
		return nil, &memoryIOError{status: 400, msg: "peers-config.json 条目过多"}
	}
	seenIDs := make(map[string]bool, len(b.Peers))
	seenHubs := make(map[string]bool, len(b.Peers))
	for i := range b.Peers {
		p := &b.Peers[i]
		p.ID = strings.TrimSpace(p.ID)
		p.HubID = strings.TrimSpace(p.HubID)
		if !isValidPeerBackupID(p.ID) || p.HubID == "" || len(p.HubID) > 128 || hasControlOrSpace(p.HubID) {
			return nil, &memoryIOError{status: 400, msg: "peers-config.json 包含非法好友标识"}
		}
		if seenIDs[p.ID] || seenHubs[p.HubID] {
			return nil, &memoryIOError{status: 400, msg: "peers-config.json 包含重复好友条目"}
		}
		seenIDs[p.ID] = true
		seenHubs[p.HubID] = true
		p.Name = normalizeOneLineText(p.Name, 80)
		if p.Name == "" {
			p.Name = p.ID
		}
		p.Note = normalizePeerNote(p.Note)
		p.Avatar = strings.TrimSpace(p.Avatar)
		if len(p.Avatar) > 128 {
			p.Avatar = capRunes(p.Avatar, 128)
		}
		normMode, ok := normalizePeerMode(p.Mode)
		if !ok {
			return nil, &memoryIOError{status: 400, msg: "peers-config.json 包含非法接待模式"}
		}
		p.Mode = normMode
		switch p.Status {
		case "active", "paused", "revoked_by_peer", "pending_incoming", "pending_outgoing":
		default:
			return nil, &memoryIOError{status: 400, msg: "peers-config.json 包含非法好友状态"}
		}
		p.LinkMode = normalizePeerLinkMode(p.LinkMode)
		p.InboundHash = strings.TrimSpace(p.InboundHash)
		if len(p.InboundHash) > 256 || hasControlOrSpace(p.InboundHash) {
			return nil, &memoryIOError{status: 400, msg: "peers-config.json 包含非法令牌摘要"}
		}
		p.OutboundToken = strings.TrimSpace(p.OutboundToken)
		if len(p.OutboundToken) > 512 || hasControlOrSpace(p.OutboundToken) {
			return nil, &memoryIOError{status: 400, msg: "peers-config.json 包含非法出站令牌"}
		}
		cleanAddrs := make([]string, 0, len(p.Addrs))
		for _, a := range p.Addrs {
			a = strings.TrimSpace(a)
			if a == "" {
				continue
			}
			u, err := url.Parse(a)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return nil, &memoryIOError{status: 400, msg: "peers-config.json 包含非法对端地址"}
			}
			cleanAddrs = append(cleanAddrs, strings.TrimRight(a, "/"))
		}
		p.Addrs = cleanAddrs
		if p.ProtocolVer <= 0 {
			p.ProtocolVer = 1
		}
	}
	for i := range b.Blocklist {
		bl := &b.Blocklist[i]
		bl.HubID = strings.TrimSpace(bl.HubID)
		if bl.HubID == "" || len(bl.HubID) > 128 || hasControlOrSpace(bl.HubID) {
			return nil, &memoryIOError{status: 400, msg: "peers-config.json 包含非法拉黑条目"}
		}
		bl.Name = normalizeOneLineText(bl.Name, 80)
		bl.TokenHash = strings.TrimSpace(bl.TokenHash)
		if len(bl.TokenHash) > 256 || hasControlOrSpace(bl.TokenHash) {
			return nil, &memoryIOError{status: 400, msg: "peers-config.json 包含非法拉黑令牌摘要"}
		}
	}
	return &b, nil
}

func importPeerBackupBundle(db *sql.DB, secrets *SecretStore, bundle *PeerBackupBundle, mode string, now time.Time) (int, error) {
	if db == nil || bundle == nil {
		return 0, nil
	}
	var existingCount int
	_ = db.QueryRow(`SELECT COUNT(*) FROM peers`).Scan(&existingCount)
	adoptIdentity := mode == "replace" || existingCount == 0

	var removedIDs []string
	if mode == "replace" {
		if rows, err := db.Query(`SELECT id FROM peers`); err == nil {
			keep := make(map[string]bool, len(bundle.Peers))
			for _, p := range bundle.Peers {
				keep[p.ID] = true
			}
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil && !keep[id] {
					removedIDs = append(removedIDs, id)
				}
			}
			rows.Close()
		}
	}

	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	setKV := func(k, v string) error {
		_, err := tx.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v)
		return err
	}
	if adoptIdentity {
		if err := setKV("hub_id", bundle.HubID); err != nil {
			return 0, err
		}
		if bundle.HubName != "" {
			if err := setKV("peer_hub_name", bundle.HubName); err != nil {
				return 0, err
			}
		}
		if bundle.HubNameConf {
			if err := setKV("peer_hub_name_confirmed", "1"); err != nil {
				return 0, err
			}
		}
		if err := setKV("peer_hub_bio", bundle.HubBio); err != nil {
			return 0, err
		}
		enVal := "0"
		if bundle.Enabled {
			enVal = "1"
		}
		if err := setKV("peer_enabled", enVal); err != nil {
			return 0, err
		}
		if bundle.CardSecret != "" {
			if err := setKV("peer_card_secret", bundle.CardSecret); err != nil {
				return 0, err
			}
		}
		if bundle.CardMode != "" {
			if err := setKV("peer_card_mode", bundle.CardMode); err != nil {
				return 0, err
			}
		}
	}

	if mode == "replace" {
		if _, err := tx.Exec(`DELETE FROM peer_outbox`); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`DELETE FROM peers`); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`DELETE FROM peer_blocklist`); err != nil {
			return 0, err
		}
	}

	nowUnix := now.Unix()
	for _, p := range bundle.Peers {
		addrsJSON, _ := json.Marshal(p.Addrs)
		createdAt := p.CreatedAt
		if createdAt <= 0 {
			createdAt = nowUnix
		}
		updatedAt := p.UpdatedAt
		if updatedAt <= 0 {
			updatedAt = nowUnix
		}
		// Clear any conflicting row with the same hub_id or inbound_hash under merge.
		if mode != "replace" {
			if _, err := tx.Exec(`DELETE FROM peers WHERE hub_id = ? AND id != ?`, p.HubID, p.ID); err != nil {
				return 0, err
			}
			if p.InboundHash != "" {
				if _, err := tx.Exec(`UPDATE peers SET inbound_hash = '' WHERE inbound_hash = ? AND id != ?`, p.InboundHash, p.ID); err != nil {
					return 0, err
				}
			}
		}
		if _, err := tx.Exec(`
			INSERT INTO peers(id, hub_id, name, note, avatar, addrs, mode, status, link_mode, inbound_hash, protocol_ver, last_ok_at, last_active_at, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				hub_id=excluded.hub_id,
				name=excluded.name,
				note=excluded.note,
				avatar=excluded.avatar,
				addrs=excluded.addrs,
				mode=excluded.mode,
				status=excluded.status,
				link_mode=excluded.link_mode,
				inbound_hash=excluded.inbound_hash,
				protocol_ver=excluded.protocol_ver,
				updated_at=excluded.updated_at
		`, p.ID, p.HubID, p.Name, p.Note, p.Avatar, string(addrsJSON), p.Mode, p.Status, p.LinkMode, p.InboundHash, p.ProtocolVer, createdAt, updatedAt); err != nil {
			return 0, err
		}
	}

	for _, bl := range bundle.Blocklist {
		blockedAt := bl.BlockedAt
		if blockedAt <= 0 {
			blockedAt = nowUnix
		}
		if _, err := tx.Exec(`
			INSERT INTO peer_blocklist(hub_id, name, blocked_at, token_hash)
			VALUES(?, ?, ?, ?)
			ON CONFLICT(hub_id) DO UPDATE SET
				name=excluded.name,
				blocked_at=excluded.blocked_at,
				token_hash=excluded.token_hash
		`, bl.HubID, bl.Name, blockedAt, bl.TokenHash); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}

	if secrets != nil {
		for _, id := range removedIDs {
			_ = secrets.Delete("peer:" + id)
		}
		for _, p := range bundle.Peers {
			if p.OutboundToken != "" {
				if err := secrets.Update("peer:"+p.ID, map[string]string{"outbound_token": p.OutboundToken}); err != nil {
					return 0, err
				}
			} else if mode == "replace" || p.Status == "revoked_by_peer" {
				_ = secrets.Delete("peer:" + p.ID)
			}
		}
	}
	return len(bundle.Peers), nil
}

// parseMemoryZip validates and extracts all .md files from zipBytes in memory
// before any disk writes occur.
func parseMemoryZip(zipBytes []byte, memDir string) ([]memoryZipEntry, error) {
	entries, _, err := parseMemoryZipFull(zipBytes, memDir)
	return entries, err
}

func parseMemoryZipFull(zipBytes []byte, memDir string) ([]memoryZipEntry, *PeerBackupBundle, error) {
	if len(zipBytes) == 0 {
		return nil, nil, &memoryIOError{status: 400, msg: "上传的压缩包为空"}
	}
	if int64(len(zipBytes)) > memoryMaxUploadBytes {
		return nil, nil, &memoryIOError{status: 413, msg: "压缩包太大了（最多 20 MiB）"}
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, nil, &memoryIOError{status: 400, msg: "无效的 .zip 压缩包"}
	}
	if len(zr.File) > memoryMaxFiles {
		return nil, nil, &memoryIOError{status: 400, msg: fmt.Sprintf("压缩包条目过多（最多 %d 个）", memoryMaxFiles)}
	}

	seen := make(map[string]bool, len(zr.File))
	var entries []memoryZipEntry
	var peerBundle *PeerBackupBundle
	var totalBytes int64

	for _, f := range zr.File {
		mode := f.Mode()
		unixType := (f.ExternalAttrs >> 16) & 0o170000
		if mode&fs.ModeSymlink != 0 || unixType == 0o120000 {
			return nil, nil, &memoryIOError{status: 400, msg: "压缩包包含禁止的软链接：" + f.Name}
		}
		if mode&(fs.ModeDevice|fs.ModeCharDevice|fs.ModeNamedPipe|fs.ModeSocket) != 0 {
			return nil, nil, &memoryIOError{status: 400, msg: "压缩包包含非法文件类型：" + f.Name}
		}
		if strings.ContainsRune(f.Name, 0) {
			return nil, nil, &memoryIOError{status: 400, msg: "压缩包包含非法路径"}
		}

		raw := strings.ReplaceAll(f.Name, "\\", "/")
		if raw == "" {
			return nil, nil, &memoryIOError{status: 400, msg: "压缩包包含空路径"}
		}
		if strings.HasPrefix(raw, "/") || (len(raw) >= 2 && isASCIIAlpha(raw[0]) && raw[1] == ':') {
			return nil, nil, &memoryIOError{status: 400, msg: "禁止导入绝对路径：" + f.Name}
		}

		isDir := f.FileInfo().IsDir() || strings.HasSuffix(raw, "/")
		trimmed := strings.TrimSuffix(raw, "/")
		if trimmed == "" {
			return nil, nil, &memoryIOError{status: 400, msg: "压缩包包含非法路径：" + f.Name}
		}
		for _, seg := range strings.Split(trimmed, "/") {
			if seg == ".." {
				return nil, nil, &memoryIOError{status: 400, msg: "检测到路径穿越（..），已拦截：" + f.Name}
			}
			if seg == "" || seg == "." {
				return nil, nil, &memoryIOError{status: 400, msg: "压缩包包含非法路径：" + f.Name}
			}
			if isHiddenOrTempName(seg) {
				return nil, nil, &memoryIOError{status: 400, msg: "压缩包包含隐藏或临时文件，已拦截：" + f.Name}
			}
		}

		clean := path.Clean(trimmed)
		if clean != trimmed || strings.HasPrefix(clean, "/") || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return nil, nil, &memoryIOError{status: 400, msg: "压缩包包含非法路径：" + f.Name}
		}

		if isDir {
			if f.UncompressedSize64 > 0 {
				return nil, nil, &memoryIOError{status: 400, msg: "压缩包包含非法目录条目：" + f.Name}
			}
			continue
		}

		isPeerBundle := clean == memoryPeerBundleFile
		if !isPeerBundle && !strings.HasSuffix(clean, ".md") {
			return nil, nil, &memoryIOError{status: 400, msg: "仅允许导入 .md 文件，已拦截：" + f.Name}
		}
		if seen[clean] {
			return nil, nil, &memoryIOError{status: 400, msg: "压缩包包含重复文件：" + clean}
		}
		seen[clean] = true

		if isPeerBundle {
			if f.UncompressedSize64 > uint64(memoryMaxPeerBundleBytes) {
				return nil, nil, &memoryIOError{status: 413, msg: "peers-config.json 超过 1 MiB 限制"}
			}
			rc, err := f.Open()
			if err != nil {
				return nil, nil, &memoryIOError{status: 400, msg: "无法读取压缩包条目：" + clean}
			}
			data, readErr := io.ReadAll(io.LimitReader(rc, memoryMaxPeerBundleBytes+1))
			rc.Close()
			if readErr != nil {
				return nil, nil, &memoryIOError{status: 400, msg: "解压失败：" + clean}
			}
			if int64(len(data)) > memoryMaxPeerBundleBytes {
				return nil, nil, &memoryIOError{status: 413, msg: "peers-config.json 超过 1 MiB 限制"}
			}
			totalBytes += int64(len(data))
			if totalBytes > memoryMaxUncompressedBytes {
				return nil, nil, &memoryIOError{status: 413, msg: "解压后总大小超过 50 MiB 限制"}
			}
			bundle, berr := parsePeerBackupBundle(data)
			if berr != nil {
				return nil, nil, berr
			}
			peerBundle = bundle
			continue
		}

		// Belt-and-suspenders check that resolved filesystem path stays strictly under memDir.
		dst := filepath.Join(memDir, filepath.FromSlash(clean))
		relCheck, err := filepath.Rel(memDir, dst)
		if err != nil || relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
			return nil, nil, &memoryIOError{status: 400, msg: "检测到路径越界，已拦截：" + f.Name}
		}

		if f.UncompressedSize64 > uint64(memoryMaxSingleFileBytes) {
			return nil, nil, &memoryIOError{status: 413, msg: "单个文件超过 5 MiB 限制：" + clean}
		}

		rc, err := f.Open()
		if err != nil {
			return nil, nil, &memoryIOError{status: 400, msg: "无法读取压缩包条目：" + clean}
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, memoryMaxSingleFileBytes+1))
		rc.Close()
		if readErr != nil {
			return nil, nil, &memoryIOError{status: 400, msg: "解压失败：" + clean}
		}
		if int64(len(data)) > memoryMaxSingleFileBytes {
			return nil, nil, &memoryIOError{status: 413, msg: "单个文件超过 5 MiB 限制：" + clean}
		}
		totalBytes += int64(len(data))
		if totalBytes > memoryMaxUncompressedBytes {
			return nil, nil, &memoryIOError{status: 413, msg: "解压后总大小超过 50 MiB 限制"}
		}

		entries = append(entries, memoryZipEntry{rel: clean, data: data, mod: f.Modified})
	}

	if len(entries) == 0 && peerBundle == nil {
		return nil, nil, &memoryIOError{status: 400, msg: "压缩包里没有可导入的 .md 记忆文件"}
	}
	return entries, peerBundle, nil
}

// backupMemoryZip snapshots routerDir/memory/ (and peer pairing config if db is provided)
// to routerDir/memory-backups/pre-import-YYYYMMDD-HHMMSS.zip.
func backupMemoryZip(routerDir string, now time.Time) (string, error) {
	return backupMemoryZipWithPeers(routerDir, nil, nil, now)
}

func backupMemoryZipWithPeers(routerDir string, db *sql.DB, secrets *SecretStore, now time.Time) (string, error) {
	backupDir := filepath.Join(routerDir, "memory-backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return "", err
	}
	if fi, err := os.Lstat(backupDir); err != nil {
		return "", err
	} else if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return "", &memoryIOError{status: 400, msg: "memory-backups 路径异常"}
	}

	stamp := now.Format("20060102-150405")
	var (
		f    *os.File
		name string
		err  error
	)
	for i := 0; i < 100; i++ {
		if i == 0 {
			name = "pre-import-" + stamp + ".zip"
		} else {
			name = fmt.Sprintf("pre-import-%s-%d.zip", stamp, i)
		}
		f, err = os.OpenFile(filepath.Join(backupDir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			break
		}
		if !os.IsExist(err) {
			return "", err
		}
	}
	if f == nil {
		return "", fmt.Errorf("create memory backup: too many backups in the same second")
	}

	dst := filepath.Join(backupDir, name)
	if _, _, err := exportMemoryZipWithPeers(filepath.Join(routerDir, "memory"), db, secrets, f); err != nil {
		f.Close()
		os.Remove(dst)
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(dst)
		return "", err
	}
	return name, nil
}

func ensureNoSymlinkPath(baseDir, relSlash string) error {
	cur := baseDir
	if fi, err := os.Lstat(cur); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return &memoryIOError{status: 400, msg: "memory 目录异常，已拒绝写入"}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	for _, seg := range strings.Split(relSlash, "/") {
		cur = filepath.Join(cur, seg)
		fi, err := os.Lstat(cur)
		if err == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				return &memoryIOError{status: 400, msg: "目标路径包含软链接，已拒绝写入：" + relSlash}
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func writeMemoryFileAtomic(dst string, data []byte, mod time.Time) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mem-import-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if !mod.IsZero() {
		_ = os.Chtimes(tmpName, mod, mod)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// importMemoryZip validates zipBytes, snapshots routerDir/memory/ into
// routerDir/memory-backups/, then writes files in merge or replace mode.
func importMemoryZip(routerDir string, zipBytes []byte, mode string, now time.Time) (*MemoryImportResult, error) {
	return importMemoryZipWithPeers(routerDir, nil, nil, zipBytes, mode, now)
}

func importMemoryZipWithPeers(routerDir string, db *sql.DB, secrets *SecretStore, zipBytes []byte, mode string, now time.Time) (*MemoryImportResult, error) {
	mode = strings.TrimSpace(strings.ToLower(mode))
	if mode == "" {
		mode = "merge"
	}
	if mode != "merge" && mode != "replace" {
		return nil, &memoryIOError{status: 400, msg: "不支持的导入模式，仅支持 merge 或 replace"}
	}

	memDir := filepath.Join(routerDir, "memory")
	entries, peerBundle, err := parseMemoryZipFull(zipBytes, memDir)
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(routerDir, 0o700); err != nil {
		return nil, err
	}
	if fi, err := os.Lstat(memDir); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return nil, &memoryIOError{status: 400, msg: "memory 目录异常，已拒绝导入"}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	if mode == "merge" {
		// Pre-check target paths for pre-existing symlinks before creating backup or writing.
		for _, ent := range entries {
			if err := ensureNoSymlinkPath(memDir, ent.rel); err != nil {
				return nil, err
			}
		}
	}

	backupName, err := backupMemoryZipWithPeers(routerDir, db, secrets, now)
	if err != nil {
		return nil, fmt.Errorf("自动备份当前记忆失败：%w", err)
	}

	if len(entries) > 0 {
		if mode == "merge" {
			if err := os.MkdirAll(memDir, 0o700); err != nil {
				return nil, err
			}
			for _, ent := range entries {
				dst := filepath.Join(memDir, filepath.FromSlash(ent.rel))
				if err := writeMemoryFileAtomic(dst, ent.data, ent.mod); err != nil {
					return nil, err
				}
			}
		} else {
			// Atomic staging swap for replace mode.
			staging, err := os.MkdirTemp(routerDir, ".memory-import-*")
			if err != nil {
				return nil, err
			}
			cleanupStaging := true
			defer func() {
				if cleanupStaging {
					os.RemoveAll(staging)
				}
			}()
			if err := os.Chmod(staging, 0o700); err != nil {
				return nil, err
			}
			_ = os.MkdirAll(filepath.Join(staging, "notes"), 0o700)
			_ = os.MkdirAll(filepath.Join(staging, "tasks", "done"), 0o700)
			_ = os.WriteFile(filepath.Join(staging, "tasks", ".keep"), nil, 0o600)
			_ = os.WriteFile(filepath.Join(staging, "tasks", "done", ".keep"), nil, 0o600)
			for _, ent := range entries {
				dst := filepath.Join(staging, filepath.FromSlash(ent.rel))
				if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
					return nil, err
				}
				if err := os.WriteFile(dst, ent.data, 0o600); err != nil {
					return nil, err
				}
				if !ent.mod.IsZero() {
					_ = os.Chtimes(dst, ent.mod, ent.mod)
				}
			}

			if _, statErr := os.Lstat(memDir); statErr == nil {
				oldDir := filepath.Join(routerDir, ".memory-old-"+randomToken()[:8])
				if err := os.Rename(memDir, oldDir); err != nil {
					return nil, err
				}
				if err := os.Rename(staging, memDir); err != nil {
					_ = os.Rename(oldDir, memDir)
					return nil, err
				}
				cleanupStaging = false
				_ = os.RemoveAll(oldDir)
			} else if os.IsNotExist(statErr) {
				if err := os.Rename(staging, memDir); err != nil {
					return nil, err
				}
				cleanupStaging = false
			} else {
				return nil, statErr
			}
		}
	}

	peersImported := 0
	if peerBundle != nil && db != nil {
		n, perr := importPeerBackupBundle(db, secrets, peerBundle, mode, now)
		if perr != nil {
			return nil, perr
		}
		peersImported = n
	}

	return &MemoryImportResult{
		OK:            true,
		Mode:          mode,
		Imported:      len(entries),
		PeersImported: peersImported,
		Backup:        backupName,
	}, nil
}

// importMemoryFromFile reads a local .zip file (enforcing size limit) and imports it.
func importMemoryFromFile(routerDir, srcPath, mode string, now time.Time) (*MemoryImportResult, error) {
	return importMemoryFromFileWithPeers(routerDir, "", srcPath, mode, now)
}

func importMemoryFromFileWithPeers(routerDir, dataDir, srcPath, mode string, now time.Time) (*MemoryImportResult, error) {
	fi, err := os.Stat(srcPath)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, &memoryIOError{status: 400, msg: "请指定 .zip 文件而不是目录"}
	}
	if fi.Size() > memoryMaxUploadBytes {
		return nil, &memoryIOError{status: 413, msg: "压缩包太大了（最多 20 MiB）"}
	}
	f, err := os.Open(srcPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, memoryMaxUploadBytes+1))
	if err != nil {
		return nil, err
	}
	var db *sql.DB
	var secrets *SecretStore
	if dataDir != "" {
		// Only open/init herd.db + secrets.json if the archive actually carries
		// peers-config.json (or herd.db already exists for pre-import backup).
		_, bundle, parseErr := parseMemoryZipFull(data, filepath.Join(routerDir, "memory"))
		if parseErr != nil {
			return nil, parseErr
		}
		dbPath := filepath.Join(dataDir, "herd.db")
		_, dbStatErr := os.Stat(dbPath)
		if bundle != nil || dbStatErr == nil {
			if err := os.MkdirAll(dataDir, 0o700); err != nil {
				return nil, err
			}
			db, err = openDB(dbPath)
			if err != nil {
				return nil, err
			}
			defer db.Close()
			secrets, err = openSecretStore(dataDir)
			if err != nil {
				return nil, err
			}
		}
	}
	return importMemoryZipWithPeers(routerDir, db, secrets, data, mode, now)
}

// ---------------------------------------------------------------- HTTP handlers

func writeMemoryIOErr(w http.ResponseWriter, err error) {
	var me *memoryIOError
	if errors.As(err, &me) {
		writeJSON(w, me.status, map[string]any{"error": me.msg})
		return
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeJSON(w, 413, map[string]any{"error": "压缩包太大了（最多 20 MiB）"})
		return
	}
	fail(w, err)
}

func (s *Server) memoryExport(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	sp.memIOMu.Lock()
	var buf bytes.Buffer
	count, peerCount, err := exportMemoryZipWithPeers(sp.memDir(), sp.db, sp.secrets, &buf)
	sp.memIOMu.Unlock()
	if err != nil {
		writeMemoryIOErr(w, err)
		return
	}
	filename := memoryExportFilename(time.Now())
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Memory-Files", strconv.Itoa(count))
	if peerCount > 0 {
		w.Header().Set("X-Memory-Peers", strconv.Itoa(peerCount))
	}
	w.WriteHeader(200)
	_, _ = w.Write(buf.Bytes())
}

func readMemoryImportPayload(w http.ResponseWriter, r *http.Request) (zipBytes []byte, mode string, err error) {
	mode = strings.TrimSpace(r.URL.Query().Get("mode"))
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))

	if mediaType == "multipart/form-data" {
		// Allow small multipart framing overhead on top of the 20 MiB file cap.
		r.Body = http.MaxBytesReader(w, r.Body, memoryMaxUploadBytes+(1<<20))
		mr, err := r.MultipartReader()
		if err != nil {
			return nil, "", &memoryIOError{status: 400, msg: "无法解析上传表单"}
		}
		var gotFile bool
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				var tooBig *http.MaxBytesError
				if errors.As(err, &tooBig) {
					return nil, "", &memoryIOError{status: 413, msg: "压缩包太大了（最多 20 MiB）"}
				}
				return nil, "", &memoryIOError{status: 400, msg: "读取上传表单失败"}
			}
			switch part.FormName() {
			case "mode":
				if mode == "" {
					b, _ := io.ReadAll(io.LimitReader(part, 64))
					mode = strings.TrimSpace(string(b))
				}
			case "file":
				if gotFile {
					part.Close()
					continue
				}
				b, readErr := io.ReadAll(io.LimitReader(part, memoryMaxUploadBytes+1))
				part.Close()
				if readErr != nil {
					var tooBig *http.MaxBytesError
					if errors.As(readErr, &tooBig) {
						return nil, "", &memoryIOError{status: 413, msg: "压缩包太大了（最多 20 MiB）"}
					}
					return nil, "", &memoryIOError{status: 400, msg: "读取上传文件失败"}
				}
				if int64(len(b)) > memoryMaxUploadBytes {
					return nil, "", &memoryIOError{status: 413, msg: "压缩包太大了（最多 20 MiB）"}
				}
				zipBytes = b
				gotFile = true
				continue
			}
			part.Close()
		}
		if !gotFile {
			return nil, "", &memoryIOError{status: 400, msg: "请选择要导入的 .zip 文件"}
		}
		return zipBytes, mode, nil
	}

	// Raw .zip upload body (used by CLI on remote nodes and API callers).
	r.Body = http.MaxBytesReader(w, r.Body, memoryMaxUploadBytes)
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, "", err
	}
	return b, mode, nil
}

func (s *Server) memoryImport(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	if sp.dreaming() {
		writeJSON(w, 409, map[string]any{"error": "Collie 正在整理记忆，请等做梦结束后再导入"})
		return
	}
	zipBytes, mode, err := readMemoryImportPayload(w, r)
	if err != nil {
		writeMemoryIOErr(w, err)
		return
	}
	sp.memIOMu.Lock()
	res, err := importMemoryZipWithPeers(sp.routerDir(), sp.db, sp.secrets, zipBytes, mode, time.Now())
	sp.memIOMu.Unlock()
	if err != nil {
		writeMemoryIOErr(w, err)
		return
	}
	if sp.peers != nil {
		sp.peers.ReloadAfterImport()
	}
	if isFile(filepath.Join(sp.memDir(), "tasks", tasksIndexFile)) {
		sp.refreshTasksIndex()
	}
	sp.bumpMemoryVersion(true)
	sp.markChanged()
	writeJSON(w, 200, res)
}

// ---------------------------------------------------------------- CLI subcommand

func cliMemory(args []string) error {
	const usage = "usage: collie memory export [file.zip]\n       collie memory import [--replace] <file.zip>"
	if len(args) == 0 {
		return fmt.Errorf("%s", usage)
	}
	switch args[0] {
	case "export":
		return cliMemoryExport(args[1:])
	case "import":
		return cliMemoryImport(args[1:])
	case "-h", "--help", "help":
		fmt.Println(usage)
		return nil
	default:
		return fmt.Errorf("unknown memory command %q\n%s", args[0], usage)
	}
}

func cliMemoryExport(args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: collie memory export [file.zip]")
	}
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Println("usage: collie memory export [file.zip]")
		return nil
	}
	now := time.Now()
	outPath := memoryExportFilename(now)
	if len(args) == 1 && strings.TrimSpace(args[0]) != "" {
		outPath = args[0]
		if fi, err := os.Stat(outPath); err == nil && fi.IsDir() {
			outPath = filepath.Join(outPath, memoryExportFilename(now))
		}
	}

	// On a computer joined via `collie node`, memory lives on the hub: download via API.
	if _, isNode := loadNodeConfig(); isNode {
		data, hdr, err := cliRawCall("GET", "/api/memory/export", nil, "")
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil && filepath.Dir(outPath) != "." {
			return err
		}
		if err := writeMemoryFileAtomic(outPath, data, time.Time{}); err != nil {
			return err
		}
		count := hdr.Get("X-Memory-Files")
		peers := hdr.Get("X-Memory-Peers")
		switch {
		case count != "" && peers != "" && peers != "0":
			fmt.Printf("exported %s memory files + %s peers -> %s\n", count, peers, outPath)
		case count != "":
			fmt.Printf("exported %s memory files -> %s\n", count, outPath)
		default:
			fmt.Printf("exported memory -> %s\n", outPath)
		}
		return nil
	}

	dataDir := collieDir()
	routerDir := filepath.Join(dataDir, "router")
	var db *sql.DB
	var secrets *SecretStore
	dbPath := filepath.Join(dataDir, "herd.db")
	if _, statErr := os.Stat(dbPath); statErr == nil {
		var openErr error
		db, openErr = openDB(dbPath)
		if openErr != nil {
			return openErr
		}
		defer db.Close()
		secrets, openErr = openSecretStore(dataDir)
		if openErr != nil {
			return openErr
		}
	}
	count, peerCount, err := exportMemoryToFileWithPeers(routerDir, db, secrets, outPath)
	if err != nil {
		return err
	}
	if peerCount > 0 {
		fmt.Printf("exported %d memory files + %d peers -> %s\n", count, peerCount, outPath)
	} else {
		fmt.Printf("exported %d memory files -> %s\n", count, outPath)
	}
	return nil
}

func cliMemoryImport(args []string) error {
	replace := false
	var pos []string
	for _, a := range args {
		switch a {
		case "--replace", "-replace":
			replace = true
		case "-h", "--help":
			fmt.Println("usage: collie memory import [--replace] <file.zip>")
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return fmt.Errorf("unknown flag %q\nusage: collie memory import [--replace] <file.zip>", a)
			}
			pos = append(pos, a)
		}
	}
	if len(pos) != 1 {
		return fmt.Errorf("usage: collie memory import [--replace] <file.zip>")
	}
	inPath := pos[0]
	mode := "merge"
	if replace {
		mode = "replace"
	}

	// On a paired remote node, upload to the hub's import API.
	if _, isNode := loadNodeConfig(); isNode {
		fi, err := os.Stat(inPath)
		if err != nil {
			return err
		}
		if fi.IsDir() {
			return fmt.Errorf("请指定 .zip 文件而不是目录")
		}
		if fi.Size() > memoryMaxUploadBytes {
			return fmt.Errorf("压缩包太大了（最多 20 MiB）")
		}
		f, err := os.Open(inPath)
		if err != nil {
			return err
		}
		defer f.Close()
		raw, _, err := cliRawCall("POST", "/api/memory/import?mode="+mode, io.LimitReader(f, memoryMaxUploadBytes), "application/zip")
		if err != nil {
			return err
		}
		var res MemoryImportResult
		if json.Unmarshal(raw, &res) == nil && res.OK {
			if res.PeersImported > 0 {
				fmt.Printf("imported %d memory files + %d peers (mode=%s, backup=%s)\n", res.Imported, res.PeersImported, res.Mode, res.Backup)
			} else {
				fmt.Printf("imported %d memory files (mode=%s, backup=%s)\n", res.Imported, res.Mode, res.Backup)
			}
			return nil
		}
		os.Stdout.Write(raw)
		return nil
	}

	dataDir := collieDir()
	routerDir := filepath.Join(dataDir, "router")
	res, err := importMemoryFromFileWithPeers(routerDir, dataDir, inPath, mode, time.Now())
	if err != nil {
		return err
	}
	if res.PeersImported > 0 {
		fmt.Printf("imported %d memory files + %d peers (mode=%s, backup=%s)\n", res.Imported, res.PeersImported, res.Mode, res.Backup)
	} else {
		fmt.Printf("imported %d memory files (mode=%s, backup=%s)\n", res.Imported, res.Mode, res.Backup)
	}
	return nil
}

func cliRawCall(method, reqPath string, body io.Reader, contentType string) ([]byte, http.Header, error) {
	base, tok, err := cliTarget()
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequest(method, base+reqPath, body)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("collie server unreachable: %w", err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, memoryMaxUploadBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode >= 300 {
		var e struct{ Error string }
		if json.Unmarshal(out, &e) == nil && e.Error != "" {
			return nil, resp.Header, fmt.Errorf("%s", e.Error)
		}
		return nil, resp.Header, fmt.Errorf("%s", strings.TrimSpace(string(out)))
	}
	return out, resp.Header, nil
}
