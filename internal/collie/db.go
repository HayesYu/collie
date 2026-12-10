package collie

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// SQLite (WAL) is the source of truth for the super-agent: the trigger inbox,
// threads, workers, conversation, timers and settings (in ~/.collie/herd.db). The process keeps a
// recent working set in memory and upserts it back; history stays in the DB.

const schema = `
PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
PRAGMA journal_size_limit=16777216;
CREATE TABLE IF NOT EXISTS kv       (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS triggers (id TEXT PRIMARY KEY, n INTEGER NOT NULL, at INTEGER NOT NULL,
                                     status TEXT NOT NULL, source TEXT NOT NULL, thread TEXT NOT NULL, data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS triggers_status ON triggers(status);
CREATE INDEX IF NOT EXISTS triggers_thread ON triggers(thread, n);
CREATE TABLE IF NOT EXISTS threads  (id TEXT PRIMARY KEY, last_at INTEGER NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS workers  (name TEXT PRIMARY KEY, created_at INTEGER NOT NULL, label TEXT NOT NULL DEFAULT '', origin_entry TEXT NOT NULL DEFAULT '', data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS entries  (id TEXT PRIMARY KEY, n INTEGER NOT NULL, at INTEGER NOT NULL, thread TEXT NOT NULL, data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS entries_thread ON entries(thread, n);
CREATE TABLE IF NOT EXISTS timers   (id TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS integrations (
    kind       TEXT PRIMARY KEY,
    enabled    INTEGER NOT NULL DEFAULT 0,
    config     TEXT NOT NULL DEFAULT '{}',
    cursor     TEXT NOT NULL DEFAULT '{}',
    updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS integration_dedup (
    source     TEXT NOT NULL,
    dedup_key  TEXT NOT NULL,
    seen_at    INTEGER NOT NULL,
    PRIMARY KEY (source, dedup_key)
);
CREATE INDEX IF NOT EXISTS integration_dedup_seen ON integration_dedup(seen_at);
CREATE TABLE IF NOT EXISTS integration_messages (
    entry_id    TEXT NOT NULL,
    kind        TEXT NOT NULL,
    chat_id     TEXT NOT NULL,
    external_id TEXT NOT NULL,
    resolved    INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    PRIMARY KEY (entry_id, kind)
);
CREATE INDEX IF NOT EXISTS integration_messages_ext ON integration_messages(kind, external_id);
CREATE TABLE IF NOT EXISTS feishu_origins (
    entry_id   TEXT PRIMARY KEY,
    app_id     TEXT NOT NULL DEFAULT '',
    chat_id    TEXT NOT NULL,
    chat_type  TEXT NOT NULL DEFAULT '',
    message_id TEXT NOT NULL DEFAULT '',
    root_id    TEXT NOT NULL DEFAULT '',
    thread_id  TEXT NOT NULL DEFAULT '',
    open_id    TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS feishu_origins_created ON feishu_origins(created_at DESC);
CREATE INDEX IF NOT EXISTS feishu_origins_group_chat ON feishu_origins(chat_id) WHERE chat_type='group';
CREATE TABLE IF NOT EXISTS feishu_group_threads (
    app_id     TEXT NOT NULL DEFAULT '',
    chat_id    TEXT NOT NULL,
    kind       TEXT NOT NULL,
    ref_id     TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (app_id, chat_id, kind, ref_id)
);
CREATE INDEX IF NOT EXISTS feishu_group_threads_updated ON feishu_group_threads(updated_at DESC);
CREATE TABLE IF NOT EXISTS peers (
    id              TEXT PRIMARY KEY,
    hub_id          TEXT NOT NULL UNIQUE,
    name            TEXT NOT NULL,
    note            TEXT NOT NULL DEFAULT '',
    avatar          TEXT NOT NULL DEFAULT '',
    addrs           TEXT NOT NULL DEFAULT '[]',
    mode            TEXT NOT NULL DEFAULT 'advise',
    status          TEXT NOT NULL DEFAULT 'active',
    link_mode       TEXT NOT NULL DEFAULT 'direct',
    inbound_hash    TEXT NOT NULL DEFAULT '',
    protocol_ver    INTEGER NOT NULL DEFAULT 1,
    last_ok_at      INTEGER NOT NULL DEFAULT 0,
    last_active_at  INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS peers_inbound_hash ON peers(inbound_hash) WHERE inbound_hash != '';
CREATE TABLE IF NOT EXISTS peer_outbox (
    seq         INTEGER PRIMARY KEY AUTOINCREMENT,
    id          TEXT NOT NULL UNIQUE,
    peer_id     TEXT NOT NULL,
    event_type  TEXT NOT NULL,
    msg_id      TEXT NOT NULL DEFAULT '',
    payload     TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS peer_outbox_peer_seq ON peer_outbox(peer_id, seq);
CREATE INDEX IF NOT EXISTS peer_outbox_expires  ON peer_outbox(expires_at);
CREATE TABLE IF NOT EXISTS peer_messages (
    msg_id          TEXT PRIMARY KEY,
    peer_id         TEXT NOT NULL,
    topic_id        TEXT NOT NULL,
    thread          TEXT NOT NULL,
    direction       TEXT NOT NULL,
    kind            TEXT NOT NULL,
    subject         TEXT NOT NULL DEFAULT '',
    body            TEXT NOT NULL DEFAULT '',
    in_reply_to     TEXT NOT NULL DEFAULT '',
    trigger_id      TEXT NOT NULL DEFAULT '',
    entry_id        TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL,
    hop             INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS peer_messages_thread ON peer_messages(thread, created_at);
CREATE INDEX IF NOT EXISTS peer_messages_peer   ON peer_messages(peer_id, created_at DESC);
CREATE INDEX IF NOT EXISTS peer_messages_entry  ON peer_messages(peer_id, entry_id) WHERE entry_id != '';
CREATE TABLE IF NOT EXISTS peer_blocklist (
    hub_id          TEXT PRIMARY KEY,
    name            TEXT NOT NULL DEFAULT '',
    blocked_at      INTEGER NOT NULL,
    token_hash      TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS approval_tokens (
    token           TEXT PRIMARY KEY,
    entry_id        TEXT NOT NULL,
    thread          TEXT NOT NULL DEFAULT '',
    action          TEXT NOT NULL DEFAULT '',
    target          TEXT NOT NULL DEFAULT '',
    payload_sha256  TEXT NOT NULL DEFAULT '',
    options_json    TEXT NOT NULL DEFAULT '[]',
    approve_opts    TEXT NOT NULL DEFAULT '[]',
    status          TEXT NOT NULL,
    picked_option   TEXT NOT NULL DEFAULT '',
    trigger_id      TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    activated_at    INTEGER NOT NULL DEFAULT 0,
    expires_at      INTEGER NOT NULL,
    used_at         INTEGER NOT NULL DEFAULT 0,
    used_action     TEXT NOT NULL DEFAULT '',
    used_target     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS approval_tokens_entry ON approval_tokens(entry_id);
CREATE INDEX IF NOT EXISTS approval_tokens_status_exp ON approval_tokens(status, expires_at);
CREATE TABLE IF NOT EXISTS search_docs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    doc_id     TEXT NOT NULL UNIQUE,
    kind       TEXT NOT NULL,
    title      TEXT NOT NULL DEFAULT '',
    body       TEXT NOT NULL DEFAULT '',
    meta       TEXT NOT NULL DEFAULT '',
    route_json TEXT NOT NULL DEFAULT '{}',
    ts         INTEGER NOT NULL DEFAULT 0,
    boost      REAL NOT NULL DEFAULT 0,
    hash       TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS search_docs_kind ON search_docs(kind);
CREATE INDEX IF NOT EXISTS search_docs_ts ON search_docs(ts);
CREATE VIRTUAL TABLE IF NOT EXISTS search_fts USING fts5(
    doc_id UNINDEXED,
    kind UNINDEXED,
    title,
    meta,
    body,
    content='',
    contentless_delete=1,
    tokenize='unicode61 remove_diacritics 2'
);
CREATE TABLE IF NOT EXISTS search_files (
    rel      TEXT PRIMARY KEY,
    size     INTEGER NOT NULL DEFAULT 0,
    mtime_ns INTEGER NOT NULL DEFAULT 0,
    hash     TEXT NOT NULL DEFAULT '',
    doc_id   TEXT NOT NULL DEFAULT ''
);
`

func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// On a brand-new database (page_count == 0), enable INCREMENTAL auto_vacuum
	// before creating tables so future deletions can reclaim dead pages without
	// requiring a full VACUUM. Existing databases with auto_vacuum=0 switch
	// cleanly during low-peak maintenance.
	var initPages int64
	if err := db.QueryRow(`PRAGMA page_count`).Scan(&initPages); err == nil && initPages == 0 {
		_, _ = db.Exec(`PRAGMA auto_vacuum=INCREMENTAL`)
	}
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	if err := migrateDB(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// migrateDB applies lossless, idempotent schema upgrades for existing databases.
func migrateDB(db *sql.DB) error {
	hasLabel, err := tableHasColumn(db, "workers", "label")
	if err != nil {
		return err
	}
	if !hasLabel {
		if _, err := db.Exec(`ALTER TABLE workers ADD COLUMN label TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasOriginEntry, err := tableHasColumn(db, "workers", "origin_entry")
	if err != nil {
		return err
	}
	if !hasOriginEntry {
		if _, err := db.Exec(`ALTER TABLE workers ADD COLUMN origin_entry TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasClaps, err := tableHasColumn(db, "entries", "claps")
	if err != nil {
		return err
	}
	if !hasClaps {
		if _, err := db.Exec(`ALTER TABLE entries ADD COLUMN claps INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS entries_claps ON entries(claps) WHERE claps > 0`); err != nil {
		return err
	}
	hasDownvoted, err := tableHasColumn(db, "entries", "downvoted")
	if err != nil {
		return err
	}
	if !hasDownvoted {
		if _, err := db.Exec(`ALTER TABLE entries ADD COLUMN downvoted INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS entries_downvoted ON entries(downvoted) WHERE downvoted != 0`); err != nil {
		return err
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS entries_inplace_target ON entries(json_extract(data, '$.re.entry'), n) WHERE json_extract(data, '$.in_place') = 1`); err != nil {
		return err
	}
	hasSourceLabel, err := tableHasColumn(db, "entries", "source_label")
	if err != nil {
		return err
	}
	if !hasSourceLabel {
		if _, err := db.Exec(`ALTER TABLE entries ADD COLUMN source_label TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasSourceURL, err := tableHasColumn(db, "entries", "source_url")
	if err != nil {
		return err
	}
	if !hasSourceURL {
		if _, err := db.Exec(`ALTER TABLE entries ADD COLUMN source_url TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasSourceHandoff, err := tableHasColumn(db, "entries", "source_handoff")
	if err != nil {
		return err
	}
	if !hasSourceHandoff {
		if _, err := db.Exec(`ALTER TABLE entries ADD COLUMN source_handoff INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	hasPeerNote, err := tableHasColumn(db, "peers", "note")
	if err != nil {
		return err
	}
	if !hasPeerNote {
		if _, err := db.Exec(`ALTER TABLE peers ADD COLUMN note TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	// #t17085: peer-synced custom assistant avatar (canonical bitmap data URL,
	// whitelist-validated on every inbound path). Empty string means the built-in
	// default border-collie mark; older rows/peers stay fully compatible.
	hasPeerAvatar, err := tableHasColumn(db, "peers", "avatar")
	if err != nil {
		return err
	}
	if !hasPeerAvatar {
		if _, err := db.Exec(`ALTER TABLE peers ADD COLUMN avatar TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasPeerLinkMode, err := tableHasColumn(db, "peers", "link_mode")
	if err != nil {
		return err
	}
	if !hasPeerLinkMode {
		if _, err := db.Exec(`ALTER TABLE peers ADD COLUMN link_mode TEXT NOT NULL DEFAULT 'direct'`); err != nil {
			return err
		}
	}
	hasPeerMsgBody, err := tableHasColumn(db, "peer_messages", "body")
	if err != nil {
		return err
	}
	if !hasPeerMsgBody {
		if _, err := db.Exec(`ALTER TABLE peer_messages ADD COLUMN body TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS peer_messages_entry ON peer_messages(peer_id, entry_id) WHERE entry_id != ''`); err != nil {
		return err
	}
	hasApprovalPayloadSHA, err := tableHasColumn(db, "approval_tokens", "payload_sha256")
	if err != nil {
		return err
	}
	if !hasApprovalPayloadSHA {
		if _, err := db.Exec(`ALTER TABLE approval_tokens ADD COLUMN payload_sha256 TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if err := migrateSearchDocsRowID(db); err != nil {
		return err
	}
	if err := migrateSearchFTSContentless(db); err != nil {
		return err
	}
	return nil
}

// migrateSearchDocsRowID upgrades the original search_docs table (doc_id TEXT
// PRIMARY KEY, implicit rowid) to an explicit INTEGER PRIMARY KEY so its rowid
// is stable across VACUUM. Existing ids are preserved verbatim because
// search_fts rows were written against those same rowids.
func migrateSearchDocsRowID(db *sql.DB) error {
	hasID, err := tableHasColumn(db, "search_docs", "id")
	if err != nil {
		return err
	}
	if hasID {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`ALTER TABLE search_docs RENAME TO search_docs_legacy`,
		`CREATE TABLE search_docs (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			doc_id     TEXT NOT NULL UNIQUE,
			kind       TEXT NOT NULL,
			title      TEXT NOT NULL DEFAULT '',
			body       TEXT NOT NULL DEFAULT '',
			meta       TEXT NOT NULL DEFAULT '',
			route_json TEXT NOT NULL DEFAULT '{}',
			ts         INTEGER NOT NULL DEFAULT 0,
			boost      REAL NOT NULL DEFAULT 0,
			hash       TEXT NOT NULL DEFAULT ''
		)`,
		`INSERT INTO search_docs(id,doc_id,kind,title,body,meta,route_json,ts,boost,hash)
			SELECT rowid,doc_id,kind,title,body,meta,route_json,ts,boost,hash FROM search_docs_legacy`,
		`DROP TABLE search_docs_legacy`,
		`CREATE INDEX IF NOT EXISTS search_docs_kind ON search_docs(kind)`,
		`CREATE INDEX IF NOT EXISTS search_docs_ts ON search_docs(ts)`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func isContentlessSearchFTS(createSQL string) bool {
	low := strings.ToLower(strings.ReplaceAll(createSQL, " ", ""))
	hasContentless := strings.Contains(low, "content=''") || strings.Contains(low, `content=""`)
	return hasContentless && strings.Contains(low, "contentless_delete=1")
}

// migrateSearchFTSContentless upgrades legacy content-storing search_fts tables
// (which duplicated every tokenized document body inside search_fts_content) to
// a contentless FTS5 index (content=”, contentless_delete=1) and repopulates
// the inverted index from search_docs while keeping rowid alignment intact.
// Existing gone-worker rows above the 4 KB cap are trimmed in the same pass.
func migrateSearchFTSContentless(db *sql.DB) error {
	var createSQL string
	err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='search_fts'`).Scan(&createSQL)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == nil && isContentlessSearchFTS(createSQL) {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DROP TABLE IF EXISTS search_fts`); err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE VIRTUAL TABLE search_fts USING fts5(
		doc_id UNINDEXED,
		kind UNINDEXED,
		title,
		meta,
		body,
		content='',
		contentless_delete=1,
		tokenize='unicode61 remove_diacritics 2'
	)`); err != nil {
		return err
	}

	insStmt, err := tx.Prepare(`INSERT INTO search_fts(rowid,doc_id,kind,title,meta,body) VALUES(?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer insStmt.Close()

	updStmt, err := tx.Prepare(`UPDATE search_docs SET body=?, hash=? WHERE id=?`)
	if err != nil {
		return err
	}
	defer updStmt.Close()

	type docRow struct {
		id        int64
		docID     string
		kind      string
		title     string
		meta      string
		body      string
		routeJSON string
		ts        int64
		boost     float64
	}
	var lastID int64
	for {
		rows, err := tx.Query(`SELECT id, doc_id, kind, title, meta, body, route_json, ts, boost
			FROM search_docs WHERE id > ? ORDER BY id ASC LIMIT 500`, lastID)
		if err != nil {
			return err
		}
		batch := make([]docRow, 0, 500)
		for rows.Next() {
			var r docRow
			if err := rows.Scan(&r.id, &r.docID, &r.kind, &r.title, &r.meta, &r.body, &r.routeJSON, &r.ts, &r.boost); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(batch) == 0 {
			break
		}
		for _, r := range batch {
			lastID = r.id
			body := r.body
			if r.kind == searchKindWorker && len(body) > searchGoneWorkerMaxBodyBytes && isGoneWorkerStatus(searchRouteStatus(r.routeJSON)) {
				body = truncateUTF8Bytes(body, searchGoneWorkerMaxBodyBytes)
				updated := searchDoc{
					DocID:     r.docID,
					Kind:      r.kind,
					Title:     r.title,
					Body:      body,
					Meta:      r.meta,
					RouteJSON: r.routeJSON,
					TS:        r.ts,
					Boost:     r.boost,
				}.withHash()
				if _, err := updStmt.Exec(body, updated.Hash, r.id); err != nil {
					return err
				}
			}
			if _, err := insStmt.Exec(r.id, r.docID, r.kind, searchIndexText(r.title), searchIndexText(r.meta), searchIndexText(body)); err != nil {
				return err
			}
		}
	}
	_ = insStmt.Close()
	_ = updStmt.Close()
	if err := tx.Commit(); err != nil {
		return err
	}
	// Reclaim WAL frames produced by the one-time FTS5 rebuild immediately.
	_, _ = walCheckpoint(db, "TRUNCATE")
	return nil
}

type walCheckpointResult struct {
	Busy         int
	Log          int
	Checkpointed int
}

const (
	walPassiveInterval     = 5 * time.Minute
	walTruncateInterval    = 30 * time.Minute
	walTruncateMinBytes    = 4 << 20  // 4 MiB: skip low-frequency TRUNCATE when WAL is small
	walTruncateUrgentBytes = 16 << 20 // 16 MiB: eligible for idle TRUNCATE on passive tick
)

func walCheckpoint(db *sql.DB, mode string) (walCheckpointResult, error) {
	if db == nil {
		return walCheckpointResult{}, nil
	}
	switch mode {
	case "PASSIVE", "FULL", "RESTART", "TRUNCATE":
	default:
		return walCheckpointResult{}, fmt.Errorf("invalid wal_checkpoint mode: %q", mode)
	}
	var res walCheckpointResult
	if err := db.QueryRow(`PRAGMA wal_checkpoint(`+mode+`)`).Scan(&res.Busy, &res.Log, &res.Checkpointed); err != nil {
		return walCheckpointResult{}, err
	}
	return res, nil
}

func walFileSize(dbPath string) int64 {
	if dbPath == "" {
		return 0
	}
	fi, err := os.Stat(dbPath + "-wal")
	if err != nil {
		return 0
	}
	return fi.Size()
}

func (sp *Super) searchBackfillIdle() bool {
	if sp == nil || sp.searchBackfillDone == nil {
		return true
	}
	select {
	case <-sp.searchBackfillDone:
		return true
	default:
		return false
	}
}

// maybeCheckpointWAL runs periodic lightweight PASSIVE checkpoints and low-frequency
// idle TRUNCATE checkpoints so herd.db-wal cannot stay bloated indefinitely.
func (sp *Super) maybeCheckpointWAL(now time.Time) (string, walCheckpointResult, bool) {
	return sp.maybeCheckpointWALWith(now, walTruncateMinBytes, walTruncateUrgentBytes)
}

func (sp *Super) maybeCheckpointWALWith(now time.Time, minTruncateBytes, urgentTruncateBytes int64) (string, walCheckpointResult, bool) {
	if sp == nil || sp.db == nil || sp.dbMaintRunning.Load() {
		return "", walCheckpointResult{}, false
	}
	if !sp.walCheckpointMu.TryLock() {
		return "", walCheckpointResult{}, false
	}
	defer sp.walCheckpointMu.Unlock()

	dbPath := ""
	if sp.dir != "" {
		dbPath = filepath.Join(sp.dir, "herd.db")
	}
	walBytes := walFileSize(dbPath)

	sp.mu.Lock()
	idle := !sp.dirty && !sp.routerLaunching && sp.handover == nil && sp.dream == nil && sp.searchBackfillIdle()
	lastPassive := sp.lastWALPassive
	lastTruncate := sp.lastWALTruncate
	sp.mu.Unlock()

	mode := ""
	switch {
	case idle && now.Sub(lastTruncate) >= walTruncateInterval && (walBytes >= minTruncateBytes || dbPath == ""):
		mode = "TRUNCATE"
	case idle && walBytes >= urgentTruncateBytes && now.Sub(lastTruncate) >= walPassiveInterval:
		mode = "TRUNCATE"
	case now.Sub(lastPassive) >= walPassiveInterval && (walBytes > 0 || dbPath == ""):
		mode = "PASSIVE"
	default:
		return "", walCheckpointResult{}, false
	}

	res, err := walCheckpoint(sp.db, mode)
	if err != nil {
		log.Printf("db: wal_checkpoint(%s): %v", mode, err)
		return mode, res, false
	}

	sp.mu.Lock()
	sp.lastWALPassive = now
	if mode == "TRUNCATE" && res.Busy == 0 {
		sp.lastWALTruncate = now
	}
	sp.mu.Unlock()
	return mode, res, true
}

func tableHasColumn(db *sql.DB, table, col string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == col {
			return true, nil
		}
	}
	return false, rows.Err()
}

func loadWorkers(db *sql.DB, into func(*Worker)) error {
	rows, err := db.Query(`SELECT label, origin_entry, data FROM workers`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var colLabel, colOrigin, data string
		if err := rows.Scan(&colLabel, &colOrigin, &data); err != nil {
			return err
		}
		w := new(Worker)
		if json.Unmarshal([]byte(data), w) == nil {
			if w.Label == "" && colLabel != "" {
				w.Label = cleanWorkerLabel(colLabel)
			} else if w.Label != "" {
				w.Label = cleanWorkerLabel(w.Label)
			}
			if w.OriginEntry == "" && colOrigin != "" {
				w.OriginEntry = strings.TrimSpace(colOrigin)
			} else if w.OriginEntry != "" {
				w.OriginEntry = strings.TrimSpace(w.OriginEntry)
			}
			if w.Topic != "" {
				w.Topic = cleanTopic(w.Topic)
			}
			into(w)
		}
	}
	return rows.Err()
}

func clampClaps(n int) int {
	if n < 0 {
		return 0
	}
	if n > maxEntryClaps {
		return maxEntryClaps
	}
	return n
}

func hydrateEntryRow(data string, colClaps, colDownvoted int, colSourceLabel, colSourceURL string, colSourceHandoff int) (*Entry, bool) {
	v := new(Entry)
	if json.Unmarshal([]byte(data), v) != nil {
		return nil, false
	}
	if colClaps > 0 && v.Claps == 0 {
		v.Claps = colClaps
	}
	v.Claps = clampClaps(v.Claps)
	if colDownvoted != 0 && !v.Downvoted {
		v.Downvoted = true
	}
	if v.SourceLabel == "" && colSourceLabel != "" {
		v.SourceLabel = colSourceLabel
	}
	if v.SourceURL == "" && colSourceURL != "" {
		v.SourceURL = colSourceURL
	}
	if !v.SourceHandoff && colSourceHandoff != 0 {
		v.SourceHandoff = true
	}
	sm := cleanSourceMeta(SourceMeta{Label: v.SourceLabel, URL: v.SourceURL, Handoff: v.SourceHandoff})
	v.SourceLabel, v.SourceURL, v.SourceHandoff = sm.Label, sm.URL, sm.Handoff
	if v.Topic != "" {
		v.Topic = cleanTopic(v.Topic)
	}
	if len(v.Reactions) > 0 {
		v.Reactions = normalizeEntryReactions(v.Reactions)
	}
	return v, true
}

func loadEntryByID(db *sql.DB, id string) *Entry {
	if db == nil || id == "" {
		return nil
	}
	var data, colSourceLabel, colSourceURL string
	var colClaps, colDownvoted, colSourceHandoff int
	if err := db.QueryRow(
		`SELECT data, claps, downvoted, source_label, source_url, source_handoff FROM entries WHERE id = ?`,
		id,
	).Scan(&data, &colClaps, &colDownvoted, &colSourceLabel, &colSourceURL, &colSourceHandoff); err != nil {
		return nil
	}
	v, ok := hydrateEntryRow(data, colClaps, colDownvoted, colSourceLabel, colSourceURL, colSourceHandoff)
	if !ok {
		return nil
	}
	return v
}

func loadEntryRows(db *sql.DB, q string, into func(*Entry), args ...any) error {
	rows, err := db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var data, colSourceLabel, colSourceURL string
		var colClaps, colDownvoted, colSourceHandoff int
		if err := rows.Scan(&data, &colClaps, &colDownvoted, &colSourceLabel, &colSourceURL, &colSourceHandoff); err != nil {
			return err
		}
		if v, ok := hydrateEntryRow(data, colClaps, colDownvoted, colSourceLabel, colSourceURL, colSourceHandoff); ok {
			into(v)
		}
	}
	return rows.Err()
}

func loadEntryRowsWithN(db *sql.DB, q string, into func(*Entry), args ...any) error {
	rows, err := db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var data, colSourceLabel, colSourceURL string
		var colClaps, colDownvoted, colSourceHandoff int
		var n int64
		if err := rows.Scan(&data, &colClaps, &colDownvoted, &colSourceLabel, &colSourceURL, &colSourceHandoff, &n); err != nil {
			return err
		}
		if v, ok := hydrateEntryRow(data, colClaps, colDownvoted, colSourceLabel, colSourceURL, colSourceHandoff); ok {
			into(v)
		}
	}
	return rows.Err()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

const (
	upsertKVSQL      = `INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`
	insertTriggerSQL = `INSERT INTO triggers(id,n,at,status,source,thread,data) VALUES(?,?,?,?,?,?,?)`
	upsertTriggerSQL = insertTriggerSQL + ` ON CONFLICT(id) DO UPDATE SET status=excluded.status, data=excluded.data`
	upsertThreadSQL  = `INSERT INTO threads(id,last_at,data) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET last_at=excluded.last_at, data=excluded.data`
	insertEntrySQL   = `INSERT INTO entries(id,n,at,thread,data,claps,downvoted,source_label,source_url,source_handoff) VALUES(?,?,?,?,?,?,?,?,?,?)`
	upsertEntrySQL   = insertEntrySQL + ` ON CONFLICT(id) DO UPDATE SET data=excluded.data, claps=excluded.claps, downvoted=excluded.downvoted, source_label=excluded.source_label, source_url=excluded.source_url, source_handoff=excluded.source_handoff`
)

func upsertEntryClaps(db *sql.DB, e *Entry) error {
	return upsertEntryClapsPinned(db, e, nil)
}

// upsertEntryClapsPinned persists a single entry mutation and refreshes its
// search document. pinned carries the caller's current pin set so the indexed
// boost keeps its +0.35 instead of being reset by every clap/downvote/pick.
func upsertEntryClapsPinned(db *sql.DB, e *Entry, pinned map[string]bool) error {
	if db == nil || e == nil || e.ID == "" {
		return nil
	}
	cp := *e
	cp.Claps = clampClaps(cp.Claps)
	sm := cleanSourceMeta(SourceMeta{Label: cp.SourceLabel, URL: cp.SourceURL, Handoff: cp.SourceHandoff})
	cp.SourceLabel, cp.SourceURL, cp.SourceHandoff = sm.Label, sm.URL, sm.Handoff
	cp.Topic = cleanTopic(cp.Topic)
	cp.Reactions = normalizeEntryReactions(cp.Reactions)
	b, err := json.Marshal(&cp)
	if err != nil {
		return err
	}
	// Keep the entry row and its search document in one transaction so a
	// clap/pick/downvote never leaves the index describing the old content.
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(
		upsertEntrySQL,
		cp.ID, idNum(cp.ID), cp.At.Unix(), cp.Thread, string(b), cp.Claps, boolToInt(cp.Downvoted), cp.SourceLabel, cp.SourceURL, boolToInt(cp.SourceHandoff),
	); err != nil {
		return err
	}
	// role=event rows are timeline chrome, never searchable content.
	if searchEntryIndexable(&cp) {
		if err := upsertSearchDoc(tx, searchDocForEntry(&cp, pinned)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// upsertEntryData persists a single Entry update (such as Pick on an off-window
// pending card) directly to SQLite without rewriting the whole working set.
func upsertEntryData(db *sql.DB, e *Entry) error {
	return upsertEntryClaps(db, e)
}
func idNum(id string) int64 {
	n, _ := strconv.ParseInt(strings.TrimLeft(id, "abcdefghijklmnopqrstuvwxyz"), 10, 64)
	return n
}

func loadRows[T any](db *sql.DB, q string, into func(*T), args ...any) error {
	rows, err := db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return err
		}
		v := new(T)
		if json.Unmarshal([]byte(data), v) == nil {
			into(v)
		}
	}
	return rows.Err()
}

func loadState(db *sql.DB, home string) (*State, error) {
	st, _, err := loadStateWithMeta(db, home)
	return st, err
}

// initState loads durable state from db, persists detected defaults on first
// initialization (when no "settings" row exists yet), and runs the one-time
// routines_default_on_v1 migration for existing databases without overwriting
// explicit user preferences or colliding with active custom timers.
func initState(db *sql.DB, home string, detect func(string) Settings) (*State, error) {
	st, kv, hasSettings, err := loadStateWithKV(db, home)
	if err != nil {
		return nil, err
	}
	if !hasSettings {
		if detect == nil {
			detect = detectDefaultSettings
		}
		st.Settings = detect(home)
		b, err := json.Marshal(st.Settings)
		if err != nil {
			return nil, err
		}
		tx, err := db.Begin()
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		if _, err := tx.Exec(`INSERT INTO kv(k,v) VALUES('settings',?) ON CONFLICT(k) DO NOTHING`, string(b)); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO NOTHING`, routinesDefaultOnV1KVKey, "1"); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return st, nil
	}
	if strings.TrimSpace(kv[routinesDefaultOnV1KVKey]) == "" {
		changed := migrateDefaultRoutinesV1(&st.Settings, st.Timers, kv)
		tx, err := db.Begin()
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		if changed {
			b, err := json.Marshal(st.Settings)
			if err != nil {
				return nil, err
			}
			if _, err := tx.Exec(`INSERT INTO kv(k,v) VALUES('settings',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b)); err != nil {
				return nil, err
			}
		}
		if _, err := tx.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, routinesDefaultOnV1KVKey, "1"); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	}
	return st, nil
}

func loadStateWithMeta(db *sql.DB, home string) (*State, bool, error) {
	st, _, hasSettings, err := loadStateWithKV(db, home)
	return st, hasSettings, err
}

func loadStateWithKV(db *sql.DB, home string) (*State, map[string]string, bool, error) {
	st := defaultState(home)
	kv := map[string]string{}
	rows, err := db.Query(`SELECT k, v FROM kv`)
	if err != nil {
		return nil, nil, false, err
	}
	for rows.Next() {
		var k, v string
		rows.Scan(&k, &v)
		kv[k] = v
	}
	rows.Close()
	st.ChatRevision, _ = strconv.Atoi(kv["chat_revision"])
	if v, ok := kv["seq"]; ok {
		st.Seq, _ = strconv.Atoi(v)
	}
	v, hasSettings := kv["settings"]
	if hasSettings {
		// Clear default-on routine pointers before unmarshaling persisted
		// settings so omitted fields remain nil (never silently overwritten).
		st.Settings.MorningBrief = nil
		st.Settings.WeeklyReview = nil
		st.Settings.StaleFollow = nil
		st.Settings.ProactiveCheckin = nil
		json.Unmarshal([]byte(v), &st.Settings)
		st.Settings.migrateReply()
	}
	if v, ok := kv["policies"]; ok {
		json.Unmarshal([]byte(v), &st.Policies)
	}
	if v, ok := kv["dismissed"]; ok {
		var ids []string
		if json.Unmarshal([]byte(v), &ids) == nil {
			for _, id := range ids {
				if id != "" {
					st.Dismissed[id] = true
				}
			}
		}
	}
	if v, ok := kv["last_read_entry_id"]; ok {
		v = strings.TrimSpace(v)
		if isValidEntryID(v) {
			st.LastReadEntryID = v
		}
	}

	var trig []*Trigger
	err = loadRows(db, `SELECT data FROM (SELECT data, n FROM triggers ORDER BY n DESC LIMIT 600) ORDER BY n`, func(t *Trigger) { trig = append(trig, t) })
	if err != nil {
		return nil, nil, false, err
	}
	// Anything still queued but older than the working set is pulled in too.
	seen := map[string]bool{}
	for _, t := range trig {
		seen[t.ID] = true
	}
	loadRows(db, `SELECT data FROM triggers WHERE status='queued' ORDER BY n`, func(t *Trigger) {
		if !seen[t.ID] {
			trig = append([]*Trigger{t}, trig...)
		}
	})
	st.Triggers = trig
	loadEntryRows(db, `SELECT data, claps, downvoted, source_label, source_url, source_handoff FROM (SELECT data, claps, downvoted, source_label, source_url, source_handoff, n FROM entries ORDER BY n DESC LIMIT 600) ORDER BY n`, func(e *Entry) { st.Entries = append(st.Entries, e) })
	loadRows(db, `SELECT data FROM threads ORDER BY last_at DESC LIMIT 500`, func(t *Thread) { st.Threads[t.ID] = t })
	if err := loadWorkers(db, func(w *Worker) { st.Workers[w.Name] = w }); err != nil {
		return nil, nil, false, err
	}
	loadRows(db, `SELECT data FROM timers`, func(t *Timer) { st.Timers = append(st.Timers, t) })
	loadNow := time.Now()
	for _, t := range st.Timers {
		if t != nil && convergeOrphanTimerRuns(t.Runs, loadNow) {
			if b, merr := json.Marshal(t); merr == nil {
				_, _ = db.Exec(`INSERT INTO timers(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data`, t.ID, string(b))
			}
		}
	}
	for _, kind := range allOfficialRoutineKinds {
		raw, ok := kv[routineKVPrefix+kind]
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		var rs routineState
		if json.Unmarshal([]byte(raw), &rs) == nil && convergeOrphanTimerRuns(rs.Runs, loadNow) {
			if b, merr := json.Marshal(rs); merr == nil {
				_, _ = db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, routineKVPrefix+kind, string(b))
			}
		}
	}

	inMemEntries := make(map[string]*Entry, len(st.Entries))
	for _, e := range st.Entries {
		if e != nil && e.ID != "" {
			inMemEntries[e.ID] = e
		}
	}
	lookupEntry := func(id string) *Entry {
		if e := inMemEntries[id]; e != nil {
			return e
		}
		return loadEntryByID(db, id)
	}

	// Restore kv.pinned and losslessly merge any kv.later IDs from interim builds
	// once, then clear kv.later so unpinned items never resurrect on restart.
	seenPinned := map[string]bool{}
	appendPinIDs := func(raw string) {
		var ids []string
		if json.Unmarshal([]byte(raw), &ids) != nil {
			return
		}
		for _, id := range ids {
			id = strings.TrimSpace(id)
			if id == "" || seenPinned[id] {
				continue
			}
			if e := lookupEntry(id); !pinnableEntry(e) {
				continue
			}
			seenPinned[id] = true
			st.Pinned = append(st.Pinned, id)
		}
	}
	if pv, hasPinned := kv["pinned"]; hasPinned {
		appendPinIDs(pv)
	}
	if lv, hasLater := kv["later"]; hasLater {
		appendPinIDs(lv)
		if n := len(st.Pinned); n > maxPinned {
			st.Pinned = append([]string(nil), st.Pinned[n-maxPinned:]...)
		}
		merged := st.Pinned
		if merged == nil {
			merged = []string{}
		}
		if b, err := json.Marshal(merged); err == nil {
			_, _ = db.Exec(`INSERT INTO kv(k,v) VALUES('pinned',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
		}
		_, _ = db.Exec(`DELETE FROM kv WHERE k = 'later'`)
	} else if n := len(st.Pinned); n > maxPinned {
		st.Pinned = append([]string(nil), st.Pinned[n-maxPinned:]...)
	}
	if ptv, hasPinnedTopics := kv["pinned_topics"]; hasPinnedTopics {
		var topics []string
		if json.Unmarshal([]byte(ptv), &topics) == nil {
			cleaned := normalizePinnedTopics(topics)
			st.PinnedTopics = cleaned
			if !slices.Equal(topics, cleaned) {
				if b, err := json.Marshal(cleaned); err == nil {
					_, _ = db.Exec(`INSERT INTO kv(k,v) VALUES('pinned_topics',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
				}
			}
		}
	}

	// Load or bootstrap kv.pending_ids, strictly pruning entries older than
	// pendingMaxAge (24h) or already answered by a subsequent user reply in SQLite.
	nowLoad := time.Now()
	cutoff := nowLoad.Add(-pendingMaxAge).Unix()
	recentByID := make(map[string]*Entry, len(st.Entries))
	recentParentOf := make(map[string]string, len(st.Entries))
	var recentOrder []*Entry
	addRecent := func(e *Entry) {
		if e == nil || e.ID == "" {
			return
		}
		if _, dup := recentByID[e.ID]; dup {
			return
		}
		recentByID[e.ID] = e
		if e.Re != nil && e.Re.Entry != "" {
			recentParentOf[e.ID] = e.Re.Entry
		}
		recentOrder = append(recentOrder, e)
	}
	loadEntryRows(db, `SELECT data, claps, downvoted, source_label, source_url, source_handoff FROM entries WHERE at >= ? ORDER BY n`, addRecent, cutoff)
	for _, e := range st.Entries {
		addRecent(e)
	}
	userRepliesByThread := map[string][]*Entry{}
	for _, e := range recentOrder {
		if e.Role == "user" && e.Re != nil && e.Re.Entry != "" {
			th := normalizeThreadID(e.Thread)
			userRepliesByThread[th] = append(userRepliesByThread[th], e)
		}
	}
	isActiveUnansweredPending := func(e *Entry) bool {
		if e == nil || e.ID == "" || e.Role != "collie" {
			return false
		}
		if st.Dismissed[e.ID] || e.Pick != nil {
			return false
		}
		opts := cleanOptions(e.Options)
		if len(opts) == 0 && !e.Check {
			return false
		}
		if !e.At.IsZero() && nowLoad.Sub(e.At) > pendingMaxAge {
			return false
		}
		th := normalizeThreadID(e.Thread)
		eNum := idNum(e.ID)
		eTopic := effectiveEntryTopicInMap(e, recentByID, st.Workers)
		for _, u := range userRepliesByThread[th] {
			if eNum > 0 && idNum(u.ID) > 0 && idNum(u.ID) <= eNum {
				continue
			}
			reID := u.Re.Entry
			if reID == e.ID {
				return false
			}
			// Walk strictly upward from reID to its ancestors so quoting an
			// upstream message never prunes later descendant pending items.
			if inReplyChain(reID, e.ID, recentParentOf) {
				uTopic := effectiveEntryTopicInMap(u, recentByID, st.Workers)
				if !topicsConflict(eTopic, uTopic) {
					return false
				}
			}
		}
		return true
	}

	if v, hasPending := kv["pending_ids"]; hasPending {
		var ids []string
		if json.Unmarshal([]byte(v), &ids) == nil {
			seenPend := map[string]bool{}
			for _, id := range ids {
				id = strings.TrimSpace(id)
				if id == "" || seenPend[id] {
					continue
				}
				e := recentByID[id]
				if e == nil {
					e = lookupEntry(id)
				}
				if !isActiveUnansweredPending(e) {
					continue
				}
				seenPend[id] = true
				st.PendingIDs = append(st.PendingIDs, id)
			}
			if n := len(st.PendingIDs); n > maxTrackedPending {
				st.PendingIDs = append([]string(nil), st.PendingIDs[n-maxTrackedPending:]...)
			}
			if len(st.PendingIDs) != len(ids) {
				pruned := st.PendingIDs
				if pruned == nil {
					pruned = []string{}
				}
				if b, err := json.Marshal(pruned); err == nil {
					_, _ = db.Exec(`INSERT INTO kv(k,v) VALUES('pending_ids',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
				}
			}
		}
	} else {
		// One-time bootstrap for existing databases: recover active (<24h),
		// unanswered --opt/--check entries from SQLite past the 600-entry window.
		seenPend := map[string]bool{}
		for _, e := range recentOrder {
			if seenPend[e.ID] || !isActiveUnansweredPending(e) {
				continue
			}
			seenPend[e.ID] = true
			st.PendingIDs = append(st.PendingIDs, e.ID)
		}
		if n := len(st.PendingIDs); n > maxTrackedPending {
			st.PendingIDs = append([]string(nil), st.PendingIDs[n-maxTrackedPending:]...)
		}
		if len(st.PendingIDs) > 0 || len(st.Entries) > 0 {
			boot := st.PendingIDs
			if boot == nil {
				boot = []string{}
			}
			if b, err := json.Marshal(boot); err == nil {
				_, _ = db.Exec(`INSERT INTO kv(k,v) VALUES('pending_ids',?) ON CONFLICT(k) DO NOTHING`, string(b))
			}
		}
	}
	return st, kv, hasSettings, nil
}

// flushCache remembers the last JSON payload persisted to SQLite for each row
// in a Super's working set so frequent flushes only upsert rows that changed.
type flushCache struct {
	kv       map[string]string
	triggers map[string]string
	threads  map[string]string
	workers  map[string]string
	entries  map[string]string
	timers   map[string]string
	// search maps search doc IDs to their indexed content hash, letting both
	// saveStateCached and the search path skip unchanged documents.
	search map[string]string
}

func newFlushCache() *flushCache {
	return &flushCache{
		kv:       map[string]string{},
		triggers: map[string]string{},
		threads:  map[string]string{},
		workers:  map[string]string{},
		entries:  map[string]string{},
		timers:   map[string]string{},
		search:   map[string]string{},
	}
}

func (c *flushCache) ensureMaps() {
	if c == nil {
		return
	}
	if c.kv == nil {
		c.kv = map[string]string{}
	}
	if c.triggers == nil {
		c.triggers = map[string]string{}
	}
	if c.threads == nil {
		c.threads = map[string]string{}
	}
	if c.workers == nil {
		c.workers = map[string]string{}
	}
	if c.entries == nil {
		c.entries = map[string]string{}
	}
	if c.timers == nil {
		c.timers = map[string]string{}
	}
	if c.search == nil {
		c.search = map[string]string{}
	}
}

func (c *flushCache) prune(st *State) {
	if c == nil || st == nil {
		return
	}
	if len(c.triggers) > len(st.Triggers) {
		keep := make(map[string]string, len(st.Triggers))
		for _, t := range st.Triggers {
			if raw, ok := c.triggers[t.ID]; ok {
				keep[t.ID] = raw
			}
		}
		c.triggers = keep
	}
	if len(c.threads) > len(st.Threads) {
		keep := make(map[string]string, len(st.Threads))
		for id := range st.Threads {
			if raw, ok := c.threads[id]; ok {
				keep[id] = raw
			}
		}
		c.threads = keep
	}
	if len(c.workers) > len(st.Workers) {
		keep := make(map[string]string, len(st.Workers))
		for name := range st.Workers {
			if raw, ok := c.workers[name]; ok {
				keep[name] = raw
			}
		}
		c.workers = keep
	}
	if len(c.entries) > len(st.Entries) {
		keep := make(map[string]string, len(st.Entries))
		for _, e := range st.Entries {
			if raw, ok := c.entries[e.ID]; ok {
				keep[e.ID] = raw
			}
		}
		c.entries = keep
	}
	if len(c.timers) > len(st.Timers) {
		keep := make(map[string]string, len(st.Timers))
		for _, t := range st.Timers {
			if raw, ok := c.timers[t.ID]; ok {
				keep[t.ID] = raw
			}
		}
		c.timers = keep
	}
	// search hashes outlive their documents when history is trimmed; rebuild the
	// keep set from the live working set so the cache stays proportional to it.
	// Memory/dream hashes live in search_files watermarks, not this map, and
	// dropped file hashes only cost one redundant idempotent re-index.
	if limit := 3*len(st.Entries) + len(st.Workers) + len(st.Threads) + 512; len(c.search) > limit {
		keep := make(map[string]string, limit)
		keepDoc := func(id string) {
			if raw, ok := c.search[id]; ok {
				keep[id] = raw
			}
		}
		for _, e := range st.Entries {
			if e == nil {
				continue
			}
			keepDoc("entry:" + e.ID)
			for _, fd := range searchDocsForEntryFiles(e) {
				keepDoc(fd.DocID)
			}
			if key := strings.ToLower(cleanTopic(e.Topic)); key != "" {
				keepDoc("topic:" + key)
			}
		}
		for name, w := range st.Workers {
			keepDoc("worker:" + name)
			if w != nil {
				if key := strings.ToLower(cleanTopic(w.Topic)); key != "" {
					keepDoc("topic:" + key)
				}
			}
		}
		for id := range st.Threads {
			keepDoc("topic:thread:" + id)
		}
		c.search = keep
	}
}

// saveState upserts the in-memory working set in one transaction.
func saveState(db *sql.DB, st *State, deletedTimers []string) error {
	return saveStateCached(db, st, deletedTimers, nil)
}

func saveStateCached(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) error {
	_, err := saveStateCachedWithSearchDelta(db, st, deletedTimers, cache)
	return err
}

func saveStateCachedWithSearchDelta(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) (map[string]string, error) {
	return saveStateWithChatDelete(db, st, deletedTimers, cache, nil)
}

func saveStateWithChatDelete(db *sql.DB, st *State, deletedTimers []string, cache *flushCache, deleteIDs []string) (map[string]string, error) {
	if cache != nil {
		cache.ensureMaps()
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	js := func(v any) string { b, _ := json.Marshal(v); return string(b) }

	pinnedSet := make(map[string]bool, len(st.Pinned))
	for _, id := range st.Pinned {
		if id != "" {
			pinnedSet[id] = true
		}
	}

	var nextKV, nextTriggers, nextThreads, nextWorkers, nextEntries, nextTimers, nextSearch map[string]string
	if cache != nil {
		nextKV = map[string]string{}
		nextTriggers = map[string]string{}
		nextThreads = map[string]string{}
		nextWorkers = map[string]string{}
		nextEntries = map[string]string{}
		nextTimers = map[string]string{}
		nextSearch = map[string]string{}
	}

	var kvStmt, trigStmt, threadStmt, workerStmt, entryStmt, timerStmt, delTimerStmt *sql.Stmt
	closeStmts := func() {
		for _, s := range []*sql.Stmt{kvStmt, trigStmt, threadStmt, workerStmt, entryStmt, timerStmt, delTimerStmt} {
			if s != nil {
				_ = s.Close()
			}
		}
	}
	defer closeStmts()

	putKV := func(k, v string) {
		if err != nil {
			return
		}
		if cache != nil && cache.kv[k] == v {
			return
		}
		if kvStmt == nil {
			kvStmt, err = tx.Prepare(upsertKVSQL)
			if err != nil {
				return
			}
		}
		if _, err = kvStmt.Exec(k, v); err == nil && nextKV != nil {
			nextKV[k] = v
		}
	}

	if len(deleteIDs) > 0 {
		putKV("chat_revision", strconv.Itoa(st.ChatRevision))
	}
	putKV("seq", strconv.Itoa(st.Seq))
	if st.hubRestart != nil {
		putKV(kvHubRestartCheckpoint, js(st.hubRestart))
	}
	putKV("settings", js(st.Settings))
	putKV("policies", js(st.Policies))
	dismissed := make([]string, 0, len(st.Dismissed))
	for id, on := range st.Dismissed {
		if on && id != "" {
			dismissed = append(dismissed, id)
		}
	}
	sort.Slice(dismissed, func(i, j int) bool {
		ni, nj := idNum(dismissed[i]), idNum(dismissed[j])
		if ni != nj {
			return ni < nj
		}
		return dismissed[i] < dismissed[j]
	})
	putKV("dismissed", js(dismissed))
	pinned := st.Pinned
	if pinned == nil {
		pinned = []string{}
	}
	if len(pinned) > maxPinned {
		pinned = pinned[len(pinned)-maxPinned:]
	}
	putKV("pinned", js(pinned))
	pinnedTopics := normalizePinnedTopics(st.PinnedTopics)
	putKV("pinned_topics", js(pinnedTopics))
	pendingIDs := st.PendingIDs
	if pendingIDs == nil {
		pendingIDs = []string{}
	}
	if len(pendingIDs) > maxTrackedPending {
		pendingIDs = pendingIDs[len(pendingIDs)-maxTrackedPending:]
	}
	putKV("pending_ids", js(pendingIDs))
	putKV("last_read_entry_id", st.LastReadEntryID)

	// Aggregate entry/worker topic titles into topic docs before the per-row
	// loops so scope=topic spans the full historical topic vocabulary.
	for _, d := range searchDocsForTopics(st) {
		if cache != nil && cache.search[d.DocID] == d.Hash {
			continue
		}
		if err = upsertSearchDoc(tx, d); err != nil {
			break
		}
		if nextSearch != nil {
			nextSearch[d.DocID] = d.Hash
		}
	}

	for _, t := range st.Triggers {
		if err != nil {
			break
		}
		raw := js(t)
		if cache != nil && cache.triggers[t.ID] == raw {
			continue
		}
		if trigStmt == nil {
			trigStmt, err = tx.Prepare(upsertTriggerSQL)
			if err != nil {
				break
			}
		}
		if _, err = trigStmt.Exec(t.ID, idNum(t.ID), t.At.Unix(), t.Status, t.Source, t.Thread, raw); err == nil && nextTriggers != nil {
			nextTriggers[t.ID] = raw
		}
	}

	for _, th := range st.Threads {
		if err != nil {
			break
		}
		raw := js(th)
		if cache != nil && cache.threads[th.ID] == raw {
			continue
		}
		if threadStmt == nil {
			threadStmt, err = tx.Prepare(upsertThreadSQL)
			if err != nil {
				break
			}
		}
		if _, err = threadStmt.Exec(th.ID, th.LastAt.Unix(), raw); err == nil {
			if nextThreads != nil {
				nextThreads[th.ID] = raw
			}
			doc := searchDocForThread(th)
			if ierr := upsertSearchDoc(tx, doc); ierr != nil {
				err = ierr
				break
			} else if nextSearch != nil {
				nextSearch[doc.DocID] = doc.Hash
			}
		}
	}

	for _, w := range st.Workers {
		if err != nil {
			break
		}
		cp := *w
		cp.Topic = cleanTopic(cp.Topic)
		raw := js(&cp)
		if cache != nil && cache.workers[w.Name] == raw {
			continue
		}
		if workerStmt == nil {
			workerStmt, err = tx.Prepare(`INSERT INTO workers(name,created_at,label,origin_entry,data) VALUES(?,?,?,?,?) ON CONFLICT(name) DO UPDATE SET label=excluded.label, origin_entry=excluded.origin_entry, data=excluded.data`)
			if err != nil {
				break
			}
		}
		if _, err = workerStmt.Exec(cp.Name, cp.CreatedAt.Unix(), cp.Label, cp.OriginEntry, raw); err == nil {
			if nextWorkers != nil {
				nextWorkers[w.Name] = raw
			}
			doc := searchDocForWorker(&cp)
			if ierr := upsertSearchDoc(tx, doc); ierr != nil {
				err = ierr
				break
			} else if nextSearch != nil {
				nextSearch[doc.DocID] = doc.Hash
			}
		}
	}

	for _, e := range st.Entries {
		if err != nil {
			break
		}
		cp := *e
		cp.Claps = clampClaps(cp.Claps)
		sm := cleanSourceMeta(SourceMeta{Label: cp.SourceLabel, URL: cp.SourceURL, Handoff: cp.SourceHandoff})
		cp.SourceLabel, cp.SourceURL, cp.SourceHandoff = sm.Label, sm.URL, sm.Handoff
		cp.Topic = cleanTopic(cp.Topic)
		cp.Reactions = normalizeEntryReactions(cp.Reactions)
		raw := js(&cp)
		if cache != nil && cache.entries[e.ID] == raw {
			continue
		}
		if entryStmt == nil {
			entryStmt, err = tx.Prepare(upsertEntrySQL)
			if err != nil {
				break
			}
		}
		if _, err = entryStmt.Exec(cp.ID, idNum(cp.ID), cp.At.Unix(), cp.Thread, raw, cp.Claps, boolToInt(cp.Downvoted), cp.SourceLabel, cp.SourceURL, boolToInt(cp.SourceHandoff)); err == nil {
			if nextEntries != nil {
				nextEntries[e.ID] = raw
			}
			// role=event rows are timeline chrome, never searchable content.
			if searchEntryIndexable(&cp) {
				doc := searchDocForEntry(&cp, pinnedSet)
				if ierr := upsertSearchDoc(tx, doc); ierr != nil {
					err = ierr
					break
				} else if nextSearch != nil {
					nextSearch[doc.DocID] = doc.Hash
				}
				for _, fd := range searchDocsForEntryFiles(&cp) {
					if ierr := upsertSearchDoc(tx, fd); ierr != nil {
						err = ierr
						break
					} else if nextSearch != nil {
						nextSearch[fd.DocID] = fd.Hash
					}
				}
			}
			if err != nil {
				break
			}
		}
	}

	for _, t := range st.Timers {
		if err != nil {
			break
		}
		raw := js(t)
		if cache != nil && cache.timers[t.ID] == raw {
			continue
		}
		if timerStmt == nil {
			timerStmt, err = tx.Prepare(`INSERT INTO timers(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data`)
			if err != nil {
				break
			}
		}
		if _, err = timerStmt.Exec(t.ID, raw); err == nil && nextTimers != nil {
			nextTimers[t.ID] = raw
		}
	}

	for _, id := range deletedTimers {
		if err != nil {
			break
		}
		if delTimerStmt == nil {
			delTimerStmt, err = tx.Prepare(`DELETE FROM timers WHERE id=?`)
			if err != nil {
				break
			}
		}
		_, err = delTimerStmt.Exec(id)
	}
	closeStmts()
	kvStmt, trigStmt, threadStmt, workerStmt, entryStmt, timerStmt, delTimerStmt = nil, nil, nil, nil, nil, nil, nil
	if err != nil {
		return nil, err
	}
	if len(deleteIDs) > 0 {
		if err := deleteChatRows(tx, deleteIDs, st, nextSearch); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if cache != nil {
		for k, v := range nextKV {
			cache.kv[k] = v
		}
		for k, v := range nextTriggers {
			cache.triggers[k] = v
		}
		for k, v := range nextThreads {
			cache.threads[k] = v
		}
		for k, v := range nextWorkers {
			cache.workers[k] = v
		}
		for k, v := range nextEntries {
			cache.entries[k] = v
		}
		for k, v := range nextTimers {
			cache.timers[k] = v
		}
		if cache.search == nil {
			cache.search = map[string]string{}
		}
		for k, v := range nextSearch {
			if v == "" {
				delete(cache.search, k)
			} else {
				cache.search[k] = v
			}
		}
		for _, id := range deletedTimers {
			delete(cache.timers, id)
		}
	}
	return nextSearch, nil
}

// threadHistory reads older triggers of a thread straight from the DB, for
// recall beyond the in-memory working set.
func threadHistory(db *sql.DB, thread string, before int64, limit int) []*Trigger {
	var out []*Trigger
	loadRows(db, `SELECT data FROM triggers WHERE thread = ? AND n < ? ORDER BY n DESC LIMIT ?`,
		func(t *Trigger) { out = append(out, t) }, thread, before, limit)
	return out
}

const entryHistoryCols = `data, claps, downvoted, source_label, source_url, source_handoff, n`

func entryHistoryQuery(thread string, before int64, limit int) (string, []any) {
	if thread == mainThread {
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n < ? ` +
			`UNION ALL ` +
			`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' AND n < ? ` +
			`ORDER BY n DESC LIMIT ?`, []any{mainThread, before, before, limit}
	}
	return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n < ? ORDER BY n DESC LIMIT ?`,
		[]any{thread, before, limit}
}

func entryHistoryUntilQuery(thread string, before, until int64, limit int) (string, []any) {
	if thread == mainThread {
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n < ? AND n >= ? ` +
			`UNION ALL ` +
			`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' AND n < ? AND n >= ? ` +
			`ORDER BY n DESC LIMIT ?`, []any{mainThread, before, until, before, until, limit}
	}
	return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n < ? AND n >= ? ORDER BY n DESC LIMIT ?`,
		[]any{thread, before, until, limit}
}

func entryHistoryAfterQuery(thread string, after int64, limit int) (string, []any) {
	if thread == mainThread {
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n > ? ` +
			`UNION ALL ` +
			`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' AND n > ? ` +
			`ORDER BY n ASC LIMIT ?`, []any{mainThread, after, after, limit}
	}
	return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n > ? ORDER BY n ASC LIMIT ?`,
		[]any{thread, after, limit}
}

func entryHistoryFromQuery(thread string, from int64, limit int) (string, []any) {
	if thread == mainThread {
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n >= ? ` +
			`UNION ALL ` +
			`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' AND n >= ? ` +
			`ORDER BY n ASC LIMIT ?`, []any{mainThread, from, from, limit}
	}
	return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n >= ? ORDER BY n ASC LIMIT ?`,
		[]any{thread, from, limit}
}

func threadEntriesQuery(thread string) (string, []any) {
	if thread == mainThread {
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? ` +
			`UNION ALL ` +
			`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' ` +
			`ORDER BY n DESC`, []any{mainThread}
	}
	return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? ORDER BY n DESC`, []any{thread}
}

// entryHistory reads a thread's chat from before entry number `before`,
// newest first, straight from the DB (memory keeps only the recent ones).
func entryHistory(db *sql.DB, thread string, before int64, limit int) []*Entry {
	if db == nil {
		return nil
	}
	var out []*Entry
	q, args := entryHistoryQuery(thread, before, limit)
	loadEntryRowsWithN(db, q, func(e *Entry) { out = append(out, e) }, args...)
	return out
}

// entryHistoryUntil reads a thread's chat from before `before` down to `until`
// (inclusive) plus up to `pad` older context entries, newest first, capped at maxRows.
func entryHistoryUntil(db *sql.DB, thread string, before, until int64, pad, maxRows int) ([]*Entry, bool) {
	if db == nil {
		return nil, false
	}
	var out []*Entry
	q, args := entryHistoryUntilQuery(thread, before, until, maxRows+1)
	loadEntryRowsWithN(db, q, func(e *Entry) { out = append(out, e) }, args...)
	if len(out) > maxRows {
		return out[:maxRows], true
	}
	if pad < 0 {
		pad = 0
	}
	tail := entryHistory(db, thread, until, pad+1)
	more := len(tail) > pad
	if more {
		tail = tail[:pad]
	}
	out = append(out, tail...)
	return out, more
}

// entryHistoryAfter reads a thread's chat strictly after entry number `after`,
// oldest first, up to `limit` rows, plus whether additional newer rows exist.
func entryHistoryAfter(db *sql.DB, thread string, after int64, limit int) ([]*Entry, bool) {
	if db == nil || limit <= 0 {
		return nil, false
	}
	var out []*Entry
	q, args := entryHistoryAfterQuery(thread, after, limit+1)
	loadEntryRowsWithN(db, q, func(e *Entry) { out = append(out, e) }, args...)
	hasNewer := len(out) > limit
	if hasNewer {
		out = out[:limit]
	}
	return out, hasNewer
}

// entryHistoryWindow reads a bidirectional window around `anchor`: up to `win`
// entries strictly older than `anchor`, `anchor` itself (when present), and up
// to `win` entries strictly newer than `anchor`, returned oldest first with
// hasOlder / hasNewer flags for both edges.
func entryHistoryWindow(db *sql.DB, thread string, anchor int64, win int) (entries []*Entry, hasOlder, hasNewer bool) {
	if db == nil || anchor <= 0 || win <= 0 {
		return nil, false, false
	}
	older := entryHistory(db, thread, anchor, win+1)
	hasOlder = len(older) > win
	if hasOlder {
		older = older[:win]
	}
	for i, j := 0, len(older)-1; i < j; i, j = i+1, j-1 {
		older[i], older[j] = older[j], older[i]
	}
	var newer []*Entry
	q, args := entryHistoryFromQuery(thread, anchor, win+2)
	loadEntryRowsWithN(db, q, func(e *Entry) { newer = append(newer, e) }, args...)
	wantNewer := win
	if len(newer) > 0 && idNum(newer[0].ID) == anchor {
		wantNewer = win + 1
	}
	hasNewer = len(newer) > wantNewer
	if hasNewer {
		newer = newer[:wantNewer]
	}
	entries = make([]*Entry, 0, len(older)+len(newer))
	entries = append(entries, older...)
	entries = append(entries, newer...)
	return entries, hasOlder, hasNewer
}

// entryInPlaceRepliesForTargets returns all in_place user replies in `thread`
// whose re.entry targets any entry ID in `targets`, ordered oldest first.
// Runs in a single batched IN (...) query backed by entries_inplace_target.
func entryInPlaceRepliesForTargets(db *sql.DB, thread string, targets []*Entry) []*Entry {
	if db == nil || len(targets) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(targets))
	ids := make([]string, 0, len(targets))
	for _, e := range targets {
		if e == nil || e.ID == "" {
			continue
		}
		if _, ok := seen[e.ID]; ok {
			continue
		}
		seen[e.ID] = struct{}{}
		ids = append(ids, e.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	var out []*Entry
	outSeen := make(map[string]struct{})
	const chunkSize = 500
	for off := 0; off < len(ids); off += chunkSize {
		end := off + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[off:end]
		placeholders := strings.Repeat("?,", len(part))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, 0, len(part)+1)
		for _, id := range part {
			args = append(args, id)
		}
		var q string
		if thread == mainThread {
			q = `SELECT ` + entryHistoryCols + ` FROM entries ` +
				`WHERE json_extract(data, '$.in_place') = 1 ` +
				`AND json_extract(data, '$.re.entry') IN (` + placeholders + `) ` +
				`AND (+thread = ? OR +thread = '') ` +
				`ORDER BY n ASC`
			args = append(args, mainThread)
		} else {
			q = `SELECT ` + entryHistoryCols + ` FROM entries ` +
				`WHERE json_extract(data, '$.in_place') = 1 ` +
				`AND json_extract(data, '$.re.entry') IN (` + placeholders + `) ` +
				`AND +thread = ? ` +
				`ORDER BY n ASC`
			args = append(args, thread)
		}
		_ = loadEntryRowsWithN(db, q, func(e *Entry) {
			if e == nil || e.ID == "" || e.Role != "user" || !e.InPlace || e.Re == nil || e.Re.Entry == "" {
				return
			}
			if thread == mainThread {
				if e.Thread != "" && e.Thread != mainThread {
					return
				}
			} else if e.Thread != thread {
				return
			}
			if _, ok := seen[e.Re.Entry]; !ok {
				return
			}
			if _, dup := outSeen[e.ID]; dup {
				return
			}
			outSeen[e.ID] = struct{}{}
			out = append(out, e)
		}, args...)
	}
	if len(out) > 1 {
		sort.Slice(out, func(i, j int) bool {
			return idNum(out[i].ID) < idNum(out[j].ID)
		})
	}
	return out
}

// threadEntries reads all stored entries of a thread from SQLite, newest first.
func threadEntries(db *sql.DB, thread string) []*Entry {
	if db == nil {
		return nil
	}
	var out []*Entry
	q, args := threadEntriesQuery(thread)
	loadEntryRowsWithN(db, q, func(e *Entry) { out = append(out, e) }, args...)
	return out
}

// loadAgentRuns restores the models agents were started with (Herdr.runs).
func loadAgentRuns(db *sql.DB, h *Herdr) {
	m := map[string][2]string{}
	var raw string
	if db.QueryRow(`SELECT v FROM kv WHERE k='agent_runs'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &m)
	}
	h.LoadRuns(m, func(m map[string][2]string) {
		b, _ := json.Marshal(m)
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('agent_runs',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b)); err != nil {
			log.Printf("save agent runs: %v", err)
		}
	})
}

// loadAgentNames restores the names Collie gave its agents (see Herdr.named)
// and keeps them saved in the kv table.
func loadAgentNames(db *sql.DB, h *Herdr) {
	m := map[string]string{}
	var raw string
	if db.QueryRow(`SELECT v FROM kv WHERE k='agent_names'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &m)
	}
	h.LoadNames(m, func(m map[string]string) {
		b, _ := json.Marshal(m)
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('agent_names',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b)); err != nil {
			log.Printf("save agent names: %v", err)
		}
	})
}

// loadMachineAliases restores custom computer display names (see
// Herdr.aliases) and keeps them saved in the kv table under machine_aliases.
func loadMachineAliases(db *sql.DB, h *Herdr) {
	m := map[string]string{}
	var raw string
	if db.QueryRow(`SELECT v FROM kv WHERE k='machine_aliases'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &m)
	}
	h.LoadMachineAliases(m, func(m map[string]string) {
		b, _ := json.Marshal(m)
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('machine_aliases',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b)); err != nil {
			log.Printf("save machine aliases: %v", err)
		}
	})
}

// ---------------------------------------------------------------- integrations storage

type IntegrationRecord struct {
	Kind      string
	Enabled   bool
	Config    json.RawMessage
	Cursor    json.RawMessage
	UpdatedAt int64
}

type IntegrationMessage struct {
	EntryID    string
	Kind       string
	ChatID     string
	ExternalID string
	Resolved   bool
	CreatedAt  int64
}

func loadIntegrations(db *sql.DB) (map[string]IntegrationRecord, error) {
	out := map[string]IntegrationRecord{}
	if db == nil {
		return out, nil
	}
	rows, err := db.Query(`SELECT kind, enabled, config, cursor, updated_at FROM integrations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var rec IntegrationRecord
		var enabled int
		var cfg, cur string
		if err := rows.Scan(&rec.Kind, &enabled, &cfg, &cur, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		rec.Enabled = enabled != 0
		if strings.TrimSpace(cfg) == "" {
			cfg = "{}"
		}
		if strings.TrimSpace(cur) == "" {
			cur = "{}"
		}
		rec.Config = json.RawMessage(cfg)
		rec.Cursor = json.RawMessage(cur)
		out[rec.Kind] = rec
	}
	return out, rows.Err()
}

func saveIntegration(db *sql.DB, rec IntegrationRecord) error {
	if db == nil {
		return nil
	}
	cfg := strings.TrimSpace(string(rec.Config))
	if cfg == "" {
		cfg = "{}"
	}
	cur := strings.TrimSpace(string(rec.Cursor))
	if cur == "" {
		cur = "{}"
	}
	enabled := 0
	if rec.Enabled {
		enabled = 1
	}
	if rec.UpdatedAt == 0 {
		rec.UpdatedAt = time.Now().Unix()
	}
	_, err := db.Exec(`
		INSERT INTO integrations(kind, enabled, config, cursor, updated_at)
		VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(kind) DO UPDATE SET
			enabled=excluded.enabled,
			config=excluded.config,
			cursor=CASE WHEN excluded.cursor='{}' AND integrations.cursor!='{}' THEN integrations.cursor ELSE excluded.cursor END,
			updated_at=excluded.updated_at`,
		rec.Kind, enabled, cfg, cur, rec.UpdatedAt)
	return err
}

func saveIntegrationCursor(db *sql.DB, kind string, cursor json.RawMessage) error {
	if db == nil {
		return nil
	}
	cur := strings.TrimSpace(string(cursor))
	if cur == "" {
		cur = "{}"
	}
	_, err := db.Exec(`
		INSERT INTO integrations(kind, enabled, config, cursor, updated_at)
		VALUES(?, 0, '{}', ?, ?)
		ON CONFLICT(kind) DO UPDATE SET cursor=excluded.cursor, updated_at=excluded.updated_at`,
		kind, cur, time.Now().Unix())
	return err
}

// dedupInsert atomically records (source, dedupKey) in SQLite. It returns true
// if the key is new and false if it was already processed.
func dedupInsert(db *sql.DB, source, dedupKey string, now time.Time) (bool, error) {
	if db == nil || source == "" || dedupKey == "" {
		return true, nil
	}
	res, err := db.Exec(`INSERT OR IGNORE INTO integration_dedup(source, dedup_key, seen_at) VALUES(?, ?, ?)`,
		source, dedupKey, now.Unix())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func dedupPrune(db *sql.DB, cutoff time.Time) (int64, error) {
	if db == nil {
		return 0, nil
	}
	res, err := db.Exec(`DELETE FROM integration_dedup WHERE seen_at < ?`, cutoff.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func saveIntegrationMessage(db *sql.DB, m IntegrationMessage) error {
	if db == nil || m.EntryID == "" || m.Kind == "" || m.ExternalID == "" {
		return nil
	}
	resolved := 0
	if m.Resolved {
		resolved = 1
	}
	if m.CreatedAt == 0 {
		m.CreatedAt = time.Now().Unix()
	}
	_, err := db.Exec(`
		INSERT INTO integration_messages(entry_id, kind, chat_id, external_id, resolved, created_at)
		VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT(entry_id, kind) DO UPDATE SET
			chat_id=excluded.chat_id,
			external_id=excluded.external_id,
			resolved=excluded.resolved`,
		m.EntryID, m.Kind, m.ChatID, m.ExternalID, resolved, m.CreatedAt)
	return err
}

func getIntegrationMessage(db *sql.DB, entryID, kind string) (*IntegrationMessage, error) {
	if db == nil || entryID == "" || kind == "" {
		return nil, nil
	}
	var m IntegrationMessage
	var resolved int
	err := db.QueryRow(`SELECT entry_id, kind, chat_id, external_id, resolved, created_at FROM integration_messages WHERE entry_id=? AND kind=?`,
		entryID, kind).Scan(&m.EntryID, &m.Kind, &m.ChatID, &m.ExternalID, &resolved, &m.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.Resolved = resolved != 0
	return &m, nil
}

func getIntegrationMessageByExternal(db *sql.DB, kind, externalID string) (*IntegrationMessage, error) {
	if db == nil || kind == "" || externalID == "" {
		return nil, nil
	}
	var m IntegrationMessage
	var resolved int
	err := db.QueryRow(`SELECT entry_id, kind, chat_id, external_id, resolved, created_at FROM integration_messages WHERE kind=? AND external_id=? LIMIT 1`,
		kind, externalID).Scan(&m.EntryID, &m.Kind, &m.ChatID, &m.ExternalID, &resolved, &m.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.Resolved = resolved != 0
	return &m, nil
}

// markIntegrationMessageResolved flips resolved 0 -> 1 atomically and reports
// whether this call performed the transition.
func markIntegrationMessageResolved(db *sql.DB, entryID, kind string) (bool, error) {
	if db == nil || entryID == "" || kind == "" {
		return false, nil
	}
	res, err := db.Exec(`UPDATE integration_messages SET resolved=1 WHERE entry_id=? AND kind=? AND resolved=0`, entryID, kind)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// FeishuOriginRecord persists the mapping from a Collie chat entry ID to the
// originating Feishu chat/message/thread anchor so topic replies survive Hub
// restarts and exceed the small in-memory cache.
type FeishuOriginRecord struct {
	EntryID   string
	AppID     string
	ChatID    string
	ChatType  string
	MessageID string
	RootID    string
	ThreadID  string
	OpenID    string
	CreatedAt int64
}

func saveFeishuOrigin(db *sql.DB, rec FeishuOriginRecord) error {
	if db == nil {
		return nil
	}
	rec.EntryID = strings.TrimSpace(rec.EntryID)
	rec.ChatID = strings.TrimSpace(rec.ChatID)
	if rec.EntryID == "" || rec.ChatID == "" {
		return nil
	}
	if rec.CreatedAt == 0 {
		rec.CreatedAt = time.Now().Unix()
	}
	_, err := db.Exec(`
		INSERT INTO feishu_origins(entry_id, app_id, chat_id, chat_type, message_id, root_id, thread_id, open_id, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(entry_id) DO UPDATE SET
			app_id=CASE WHEN excluded.app_id!='' THEN excluded.app_id ELSE feishu_origins.app_id END,
			chat_id=excluded.chat_id,
			chat_type=excluded.chat_type,
			message_id=excluded.message_id,
			root_id=excluded.root_id,
			thread_id=excluded.thread_id,
			open_id=excluded.open_id,
			created_at=excluded.created_at`,
		rec.EntryID, strings.TrimSpace(rec.AppID), rec.ChatID,
		strings.ToLower(strings.TrimSpace(rec.ChatType)),
		strings.TrimSpace(rec.MessageID), strings.TrimSpace(rec.RootID),
		strings.TrimSpace(rec.ThreadID), strings.TrimSpace(rec.OpenID), rec.CreatedAt)
	return err
}

func getFeishuOrigin(db *sql.DB, entryID, appID string) (*FeishuOriginRecord, error) {
	if db == nil {
		return nil, nil
	}
	entryID = strings.TrimSpace(entryID)
	appID = strings.TrimSpace(appID)
	if entryID == "" {
		return nil, nil
	}
	var rec FeishuOriginRecord
	err := db.QueryRow(`
		SELECT entry_id, app_id, chat_id, chat_type, message_id, root_id, thread_id, open_id, created_at
		FROM feishu_origins
		WHERE entry_id=? AND (?='' OR app_id='' OR app_id=?)`,
		entryID, appID, appID).Scan(
		&rec.EntryID, &rec.AppID, &rec.ChatID, &rec.ChatType,
		&rec.MessageID, &rec.RootID, &rec.ThreadID, &rec.OpenID, &rec.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// loadFeishuOrigins returns up to limit most recent persisted Feishu origins
// ordered chronologically (oldest first) so callers can rehydrate caches and
// last-seen route markers deterministically.
func loadFeishuOrigins(db *sql.DB, appID string, limit int) ([]FeishuOriginRecord, error) {
	if db == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 1000
	}
	appID = strings.TrimSpace(appID)
	rows, err := db.Query(`
		SELECT entry_id, app_id, chat_id, chat_type, message_id, root_id, thread_id, open_id, created_at
		FROM (
			SELECT rowid, entry_id, app_id, chat_id, chat_type, message_id, root_id, thread_id, open_id, created_at
			FROM feishu_origins
			WHERE (?='' OR app_id='' OR app_id=?)
			ORDER BY created_at DESC, rowid DESC
			LIMIT ?
		)
		ORDER BY created_at ASC, rowid ASC`,
		appID, appID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeishuOriginRecord
	for rows.Next() {
		var rec FeishuOriginRecord
		if err := rows.Scan(
			&rec.EntryID, &rec.AppID, &rec.ChatID, &rec.ChatType,
			&rec.MessageID, &rec.RootID, &rec.ThreadID, &rec.OpenID, &rec.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// pruneFeishuOrigins keeps at most maxRows newest rows in feishu_origins so
// the table stays strictly bounded across long-lived hubs.
func pruneFeishuOrigins(db *sql.DB, maxRows int) (int64, error) {
	if db == nil || maxRows <= 0 {
		return 0, nil
	}
	res, err := db.Exec(`
		DELETE FROM feishu_origins
		WHERE entry_id NOT IN (
			SELECT entry_id FROM feishu_origins
			ORDER BY created_at DESC, rowid DESC
			LIMIT ?
		)`, maxRows)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

const (
	feishuGroupRefThread = "thread"
	feishuGroupRefRoot   = "root"
	feishuGroupRefBotMsg = "bot_msg"
)

// FeishuGroupThreadRecord persists group thread/root participation and
// outbound bot message anchors so group_mention_only=true follow-ups survive
// Hub restarts without amnesia.
type FeishuGroupThreadRecord struct {
	AppID     string
	ChatID    string
	Kind      string // "thread" | "root" | "bot_msg"
	RefID     string
	UpdatedAt int64
}

func saveFeishuGroupThread(db *sql.DB, rec FeishuGroupThreadRecord) error {
	if db == nil {
		return nil
	}
	rec.ChatID = strings.TrimSpace(rec.ChatID)
	rec.Kind = strings.TrimSpace(rec.Kind)
	rec.RefID = strings.TrimSpace(rec.RefID)
	if rec.ChatID == "" || rec.Kind == "" || rec.RefID == "" {
		return nil
	}
	if rec.UpdatedAt == 0 {
		rec.UpdatedAt = time.Now().Unix()
	}
	_, err := db.Exec(`
		INSERT INTO feishu_group_threads(app_id, chat_id, kind, ref_id, updated_at)
		VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(app_id, chat_id, kind, ref_id) DO UPDATE SET
			updated_at=CASE WHEN excluded.updated_at > feishu_group_threads.updated_at THEN excluded.updated_at ELSE feishu_group_threads.updated_at END`,
		strings.TrimSpace(rec.AppID), rec.ChatID, rec.Kind, rec.RefID, rec.UpdatedAt)
	return err
}

func hasFeishuGroupThread(db *sql.DB, appID, chatID, kind, refID string) (bool, error) {
	if db == nil {
		return false, nil
	}
	appID = strings.TrimSpace(appID)
	chatID = strings.TrimSpace(chatID)
	kind = strings.TrimSpace(kind)
	refID = strings.TrimSpace(refID)
	if chatID == "" || kind == "" || refID == "" {
		return false, nil
	}
	var one int
	err := db.QueryRow(`
		SELECT 1
		FROM feishu_group_threads
		WHERE (?='' OR app_id='' OR app_id=?) AND chat_id=? AND kind=? AND ref_id=?
		LIMIT 1`,
		appID, appID, chatID, kind, refID).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// hasFeishuGroupOrigin checks persisted feishu_origins rows for a matching
// group thread_id or canonical root_id (root_id, or message_id when root_id is
// empty), providing seamless backward compatibility for pre-existing databases
// and SQLite fallback beyond the in-memory cache cap.
func hasFeishuGroupOrigin(db *sql.DB, appID, chatID, threadID, rootID string) (bool, error) {
	if db == nil {
		return false, nil
	}
	appID = strings.TrimSpace(appID)
	chatID = strings.TrimSpace(chatID)
	threadID = strings.TrimSpace(threadID)
	rootID = strings.TrimSpace(rootID)
	if chatID == "" || (threadID == "" && rootID == "") {
		return false, nil
	}
	var one int
	err := db.QueryRow(`
		SELECT 1
		FROM feishu_origins
		WHERE (?='' OR app_id='' OR app_id=?)
		  AND chat_id=?
		  AND chat_type='group'
		  AND (
		    (? != '' AND thread_id = ?)
		    OR (? != '' AND (CASE WHEN root_id != '' THEN root_id ELSE message_id END) = ?)
		  )
		LIMIT 1`,
		appID, appID, chatID, threadID, threadID, rootID, rootID).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// loadFeishuGroupThreads returns up to limit most recent persisted group thread
// participation records ordered chronologically (oldest first) for deterministic
// cache rehydration.
func loadFeishuGroupThreads(db *sql.DB, appID string, limit int) ([]FeishuGroupThreadRecord, error) {
	if db == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 1000
	}
	appID = strings.TrimSpace(appID)
	rows, err := db.Query(`
		SELECT app_id, chat_id, kind, ref_id, updated_at
		FROM (
			SELECT rowid, app_id, chat_id, kind, ref_id, updated_at
			FROM feishu_group_threads
			WHERE (?='' OR app_id='' OR app_id=?)
			ORDER BY updated_at DESC, rowid DESC
			LIMIT ?
		)
		ORDER BY updated_at ASC, rowid ASC`,
		appID, appID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeishuGroupThreadRecord
	for rows.Next() {
		var rec FeishuGroupThreadRecord
		if err := rows.Scan(&rec.AppID, &rec.ChatID, &rec.Kind, &rec.RefID, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// pruneFeishuGroupThreads keeps at most maxRows newest rows in
// feishu_group_threads so the table stays bounded across long-lived hubs.
func pruneFeishuGroupThreads(db *sql.DB, maxRows int) (int64, error) {
	if db == nil || maxRows <= 0 {
		return 0, nil
	}
	res, err := db.Exec(`
		DELETE FROM feishu_group_threads
		WHERE rowid NOT IN (
			SELECT rowid FROM feishu_group_threads
			ORDER BY updated_at DESC, rowid DESC
			LIMIT ?
		)`, maxRows)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
