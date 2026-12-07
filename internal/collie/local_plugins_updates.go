package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	localPluginUpdateCheckInterval   = 30 * time.Minute
	localPluginUpdateInitialDelay    = 10 * time.Second
	localPluginUpdateCacheTTL        = 30 * time.Minute
	localPluginUpdateCheckTimeout    = 10 * time.Second
	localPluginSubpathInspectTimeout = 30 * time.Second
	localPluginUpdateBackoffBase     = 2 * time.Minute
	localPluginUpdateBackoffMax      = 30 * time.Minute
	localPluginUpdateMaxConcurrency  = 4
	localPluginCatalogMaxBytes       = 512 * 1024
)

type cachedPluginUpdate struct {
	checkedAt        time.Time
	nextAllowedAt    time.Time
	consecutiveFail  int
	installedVer     string
	installedCommit  string
	installedTree    string
	installedSHA     string
	latestVersion    string
	latestCommit     string
	updateAvailable  bool
	subpathInspected bool
	errMsg           string
}

type pluginCatalogEntry struct {
	ID              string `json:"id"`
	Version         string `json:"version,omitempty"`
	LatestVersion   string `json:"latest_version,omitempty"`
	Commit          string `json:"commit,omitempty"`
	SubpathTreeHash string `json:"subpath_tree_hash,omitempty"`
}

func (e pluginCatalogEntry) effectiveVersion() string {
	if v := strings.TrimSpace(e.LatestVersion); v != "" {
		return v
	}
	return strings.TrimSpace(e.Version)
}

type cachedPluginCatalog struct {
	url             string
	checkedAt       time.Time
	nextAllowedAt   time.Time
	consecutiveFail int
	entries         map[string]pluginCatalogEntry
	errMsg          string
}

func (m *LocalPluginManager) now() time.Time {
	m.mu.Lock()
	fn := m.nowFn
	m.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

func (m *LocalPluginManager) ensureUpdateStateLocked() {
	if m.updateCache == nil {
		m.updateCache = map[string]cachedPluginUpdate{}
	}
}

func (m *LocalPluginManager) effectiveUpdateInterval() time.Duration {
	m.mu.Lock()
	d := m.updateCheckInterval
	m.mu.Unlock()
	if d > 0 {
		return d
	}
	return localPluginUpdateCheckInterval
}

func (m *LocalPluginManager) effectiveUpdateInitialDelay() time.Duration {
	m.mu.Lock()
	d := m.updateInitialDelay
	m.mu.Unlock()
	if d > 0 {
		return d
	}
	if d < 0 {
		return 0
	}
	return localPluginUpdateInitialDelay
}

func (m *LocalPluginManager) effectiveUpdateCacheTTL() time.Duration {
	m.mu.Lock()
	d := m.updateCacheTTL
	m.mu.Unlock()
	if d > 0 {
		return d
	}
	return localPluginUpdateCacheTTL
}

func (m *LocalPluginManager) effectiveUpdateCheckTimeout() time.Duration {
	m.mu.Lock()
	d := m.updateCheckTimeout
	m.mu.Unlock()
	if d > 0 {
		return d
	}
	return localPluginUpdateCheckTimeout
}

func (m *LocalPluginManager) effectiveSubpathInspectTimeout() time.Duration {
	m.mu.Lock()
	d := m.updateCheckTimeout
	m.mu.Unlock()
	if d > 0 {
		return d
	}
	return localPluginSubpathInspectTimeout
}

func (m *LocalPluginManager) effectiveUpdateBackoffBase() time.Duration {
	m.mu.Lock()
	d := m.updateBackoffBase
	m.mu.Unlock()
	if d > 0 {
		return d
	}
	return localPluginUpdateBackoffBase
}

func (m *LocalPluginManager) effectiveUpdateBackoffMax() time.Duration {
	m.mu.Lock()
	d := m.updateBackoffMax
	m.mu.Unlock()
	if d > 0 {
		return d
	}
	return localPluginUpdateBackoffMax
}

func (m *LocalPluginManager) computeUpdateBackoffLocked(consecutiveFail int) time.Duration {
	base := m.updateBackoffBase
	if base <= 0 {
		base = localPluginUpdateBackoffBase
	}
	maxD := m.updateBackoffMax
	if maxD <= 0 {
		maxD = localPluginUpdateBackoffMax
	}
	if maxD < base {
		maxD = base
	}
	if consecutiveFail <= 1 {
		return base
	}
	shift := consecutiveFail - 1
	if shift > 6 {
		shift = 6
	}
	d := base << shift
	if d <= 0 || d > maxD {
		return maxD
	}
	return d
}

func (m *LocalPluginManager) effectiveUpdateCatalogURL() string {
	m.mu.Lock()
	u := strings.TrimSpace(m.updateCatalogURL)
	m.mu.Unlock()
	if u != "" {
		return u
	}
	return strings.TrimSpace(os.Getenv("COLLIE_PLUGIN_CATALOG_URL"))
}

func (m *LocalPluginManager) isPeriodicUpdateDisabled() bool {
	m.mu.Lock()
	disabled := m.updateDisabled
	m.mu.Unlock()
	if disabled {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("COLLIE_PLUGIN_UPDATE_CHECK"))) {
	case "0", "false", "off", "no":
		return true
	}
	return false
}

func cachedUpdateMatchesInstalled(c cachedPluginUpdate, it *discoveredLocalPlugin) bool {
	if it == nil || c.checkedAt.IsZero() {
		return false
	}
	return c.installedVer == it.manifest.Version &&
		c.installedCommit == it.meta.Commit &&
		c.installedTree == it.meta.SubpathTreeHash &&
		c.installedSHA == it.meta.ManifestSHA256
}

func (m *LocalPluginManager) cachedUpdateFor(it *discoveredLocalPlugin) (cachedPluginUpdate, bool) {
	if m == nil || it == nil || it.readOnly {
		return cachedPluginUpdate{}, false
	}
	m.mu.Lock()
	c, ok := m.updateCache[it.id]
	m.mu.Unlock()
	if !ok || !cachedUpdateMatchesInstalled(c, it) {
		return cachedPluginUpdate{}, false
	}
	return c, true
}

func (m *LocalPluginManager) recordPluginUpdateCheckSuccess(it *discoveredLocalPlugin, latestVer, latestCommit string, updateAvailable bool) {
	m.recordPluginUpdateCheckResult(it, latestVer, latestCommit, updateAvailable, false)
}

func (m *LocalPluginManager) recordPluginUpdateCheckResult(it *discoveredLocalPlugin, latestVer, latestCommit string, updateAvailable, subpathInspected bool) {
	if m == nil || it == nil {
		return
	}
	now := m.now()
	m.mu.Lock()
	m.ensureUpdateStateLocked()
	m.updateCache[it.id] = cachedPluginUpdate{
		checkedAt:        now,
		nextAllowedAt:    time.Time{},
		consecutiveFail:  0,
		installedVer:     it.manifest.Version,
		installedCommit:  it.meta.Commit,
		installedTree:    it.meta.SubpathTreeHash,
		installedSHA:     it.meta.ManifestSHA256,
		latestVersion:    strings.TrimSpace(latestVer),
		latestCommit:     strings.TrimSpace(latestCommit),
		updateAvailable:  updateAvailable,
		subpathInspected: subpathInspected,
		errMsg:           "",
	}
	m.mu.Unlock()
}

func (m *LocalPluginManager) reuseInspectedSubpathCache(it *discoveredLocalPlugin, remoteSHA string) bool {
	if m == nil || it == nil || strings.TrimSpace(remoteSHA) == "" {
		return false
	}
	m.mu.Lock()
	prev, ok := m.updateCache[it.id]
	m.mu.Unlock()
	if !ok || !cachedUpdateMatchesInstalled(prev, it) || !prev.subpathInspected || prev.errMsg != "" {
		return false
	}
	if !gitCommitMatches(prev.latestCommit, remoteSHA) {
		return false
	}
	m.recordPluginUpdateCheckResult(it, prev.latestVersion, shortCommitHash(remoteSHA), prev.updateAvailable, true)
	return true
}

func (m *LocalPluginManager) recordPluginUpdateCheckError(it *discoveredLocalPlugin, rawErr string) {
	if m == nil || it == nil {
		return
	}
	now := m.now()
	msg := redactPluginText(m.secrets, sanitizeUpdateErr(strings.TrimSpace(rawErr)))
	if len(msg) > 240 {
		msg = msg[:240] + "…"
	}
	m.mu.Lock()
	m.ensureUpdateStateLocked()
	prev := m.updateCache[it.id]
	fails := 1
	if cachedUpdateMatchesInstalled(prev, it) && prev.consecutiveFail > 0 {
		fails = prev.consecutiveFail + 1
	}
	backoff := m.computeUpdateBackoffLocked(fails)
	next := cachedPluginUpdate{
		checkedAt:       now,
		nextAllowedAt:   now.Add(backoff),
		consecutiveFail: fails,
		installedVer:    it.manifest.Version,
		installedCommit: it.meta.Commit,
		installedTree:   it.meta.SubpathTreeHash,
		installedSHA:    it.meta.ManifestSHA256,
		errMsg:          msg,
	}
	if cachedUpdateMatchesInstalled(prev, it) && prev.updateAvailable {
		next.latestVersion = prev.latestVersion
		next.latestCommit = prev.latestCommit
		next.updateAvailable = true
	}
	m.updateCache[it.id] = next
	m.mu.Unlock()
}

func (m *LocalPluginManager) clearPluginUpdateCache(id string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if id == "" {
		m.updateCache = map[string]cachedPluginUpdate{}
	} else {
		delete(m.updateCache, id)
	}
	m.mu.Unlock()
}

func (m *LocalPluginManager) markPluginUpToDate(it *discoveredLocalPlugin, commit string) {
	if m == nil || it == nil {
		return
	}
	m.recordPluginUpdateCheckSuccess(it, it.manifest.Version, commit, false)
}

func validatePluginCatalogURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("empty catalog URL")
	}
	if len(s) > localPluginMaxWebURLLen || strings.ContainsAny(s, " \t\r\n\x00") {
		return "", errors.New("invalid plugin catalog URL")
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", errors.New("invalid plugin catalog URL")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", errors.New("plugin catalog URL must use https://")
	}
	if u.User != nil {
		return "", errors.New("plugin catalog URL must not contain embedded credentials")
	}
	return u.String(), nil
}

func parsePluginCatalogJSON(raw []byte) (map[string]pluginCatalogEntry, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return map[string]pluginCatalogEntry{}, nil
	}
	out := map[string]pluginCatalogEntry{}
	addEntry := func(id string, e pluginCatalogEntry) {
		normID := strings.ToLower(strings.TrimSpace(id))
		if normID == "" {
			normID = strings.ToLower(strings.TrimSpace(e.ID))
		}
		if normID == "" {
			return
		}
		e.ID = normID
		e.Version = strings.TrimSpace(e.Version)
		e.LatestVersion = strings.TrimSpace(e.LatestVersion)
		e.Commit = strings.TrimSpace(e.Commit)
		e.SubpathTreeHash = normalizeGitTreeHash(e.SubpathTreeHash)
		out[normID] = e
	}

	if strings.HasPrefix(trimmed, "[") {
		var list []pluginCatalogEntry
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("parse plugin catalog array: %w", err)
		}
		for _, e := range list {
			addEntry(e.ID, e)
		}
		return out, nil
	}

	var envelope struct {
		Plugins json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("parse plugin catalog: %w", err)
	}
	pRaw := strings.TrimSpace(string(envelope.Plugins))
	if pRaw == "" || pRaw == "null" {
		return out, nil
	}
	if strings.HasPrefix(pRaw, "[") {
		var list []pluginCatalogEntry
		if err := json.Unmarshal(envelope.Plugins, &list); err != nil {
			return nil, fmt.Errorf("parse plugin catalog plugins array: %w", err)
		}
		for _, e := range list {
			addEntry(e.ID, e)
		}
		return out, nil
	}
	if strings.HasPrefix(pRaw, "{") {
		var byID map[string]pluginCatalogEntry
		if err := json.Unmarshal(envelope.Plugins, &byID); err != nil {
			return nil, fmt.Errorf("parse plugin catalog plugins map: %w", err)
		}
		for id, e := range byID {
			addEntry(id, e)
		}
		return out, nil
	}
	return nil, errors.New("unsupported plugin catalog format")
}

func (m *LocalPluginManager) defaultFetchPluginCatalog(ctx context.Context, catalogURL string) (map[string]pluginCatalogEntry, error) {
	cleanURL, err := validatePluginCatalogURL(catalogURL)
	if err != nil {
		return nil, err
	}
	tctx, cancel := context.WithTimeout(ctx, m.effectiveUpdateCheckTimeout())
	defer cancel()

	client := &http.Client{
		Transport: newUpdateTransport(false),
		Timeout:   m.effectiveUpdateCheckTimeout(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if _, verr := validatePluginCatalogURL(req.URL.String()); verr != nil {
				return verr
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(tctx, http.MethodGet, cleanURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "collie/"+version)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("catalog HTTP %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, localPluginCatalogMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > localPluginCatalogMaxBytes {
		return nil, fmt.Errorf("catalog response exceeds %d bytes", localPluginCatalogMaxBytes)
	}
	return parsePluginCatalogJSON(body)
}

func (m *LocalPluginManager) fetchCatalogEntries(ctx context.Context, force bool) (entries map[string]pluginCatalogEntry, errMsg string, configured bool) {
	rawURL := m.effectiveUpdateCatalogURL()
	if rawURL == "" {
		return nil, "", false
	}
	now := m.now()
	ttl := m.effectiveUpdateCacheTTL()

	m.mu.Lock()
	cached := m.updateCatalogCache
	fetchFn := m.fetchCatalogFn
	m.mu.Unlock()

	if !force && cached.url == rawURL && !cached.checkedAt.IsZero() {
		if cached.errMsg == "" && now.Before(cached.checkedAt.Add(ttl)) {
			return cached.entries, "", true
		}
		if cached.errMsg != "" && now.Before(cached.nextAllowedAt) {
			return cached.entries, cached.errMsg, true
		}
	}

	if fetchFn == nil {
		fetchFn = m.defaultFetchPluginCatalog
	}
	fetched, err := fetchFn(ctx, rawURL)
	if err != nil {
		msg := redactPluginText(m.secrets, sanitizeUpdateErr(err.Error()))
		m.mu.Lock()
		fails := 1
		if m.updateCatalogCache.url == rawURL && m.updateCatalogCache.consecutiveFail > 0 {
			fails = m.updateCatalogCache.consecutiveFail + 1
		}
		prevEntries := m.updateCatalogCache.entries
		if m.updateCatalogCache.url != rawURL {
			prevEntries = nil
		}
		m.updateCatalogCache = cachedPluginCatalog{
			url:             rawURL,
			checkedAt:       now,
			nextAllowedAt:   now.Add(m.computeUpdateBackoffLocked(fails)),
			consecutiveFail: fails,
			entries:         prevEntries,
			errMsg:          msg,
		}
		m.mu.Unlock()
		return prevEntries, msg, true
	}

	m.mu.Lock()
	m.updateCatalogCache = cachedPluginCatalog{
		url:       rawURL,
		checkedAt: now,
		entries:   fetched,
	}
	m.mu.Unlock()
	return fetched, "", true
}

func isHexCommitHash(raw string) bool {
	s := strings.TrimSpace(raw)
	if len(s) < 7 || len(s) > 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func gitCommitMatches(installedCommit, remoteSHA string) bool {
	a := strings.ToLower(strings.TrimSpace(installedCommit))
	b := strings.ToLower(strings.TrimSpace(remoteSHA))
	if !isHexCommitHash(a) || !isHexCommitHash(b) {
		return false
	}
	return strings.HasPrefix(b, a) || strings.HasPrefix(a, b)
}

func shortCommitHash(sha string) string {
	s := strings.ToLower(strings.TrimSpace(sha))
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func stripLeadingV(ver string) string {
	s := strings.TrimSpace(ver)
	if len(s) > 1 && (s[0] == 'v' || s[0] == 'V') && s[1] >= '0' && s[1] <= '9' {
		return s[1:]
	}
	return s
}

func hasSemverPrerelease(ver string) bool {
	s := strings.TrimSpace(ver)
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	return strings.Contains(s, "-")
}

func isNewerPluginVersion(candidate, current string) bool {
	cand := stripLeadingV(candidate)
	cur := stripLeadingV(current)
	if cand == "" || cand == cur {
		return false
	}
	cParts, cOK := parsePluginSemver(cand)
	curParts, curOK := parsePluginSemver(cur)
	if cOK && curOK {
		cmp := comparePluginSemver(cParts, curParts)
		if cmp != 0 {
			return cmp > 0
		}
		// Same major.minor.patch: stable release is newer than pre-release.
		return hasSemverPrerelease(cur) && !hasSemverPrerelease(cand)
	}
	return cand != cur
}

func parseGitLsRemoteOutput(raw string) (refs map[string]string, tags map[string]string) {
	refs = map[string]string{}
	tags = map[string]string{}
	peeled := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sha := strings.ToLower(strings.TrimSpace(fields[0]))
		refName := strings.TrimSpace(fields[1])
		if !isHexCommitHash(sha) || refName == "" {
			continue
		}
		refs[refName] = sha
		if strings.HasPrefix(refName, "refs/tags/") {
			tagName := strings.TrimPrefix(refName, "refs/tags/")
			isPeeled := strings.HasSuffix(tagName, "^{}")
			if isPeeled {
				tagName = strings.TrimSuffix(tagName, "^{}")
			}
			if tagName == "" {
				continue
			}
			if isPeeled || !peeled[tagName] {
				tags[tagName] = sha
				if isPeeled {
					peeled[tagName] = true
				}
			}
		}
	}
	return refs, tags
}

func resolveRemoteRefSHA(refs map[string]string, tags map[string]string, ref string) string {
	r := strings.TrimSpace(ref)
	if r == "" || r == "HEAD" {
		if sha := refs["HEAD"]; sha != "" {
			return sha
		}
		if sha := refs["refs/heads/main"]; sha != "" {
			return sha
		}
		if sha := refs["refs/heads/master"]; sha != "" {
			return sha
		}
		return ""
	}
	if sha := refs["refs/heads/"+r]; sha != "" {
		return sha
	}
	if sha := tags[r]; sha != "" {
		return sha
	}
	if sha := refs["refs/tags/"+r+"^{}"]; sha != "" {
		return sha
	}
	if sha := refs["refs/tags/"+r]; sha != "" {
		return sha
	}
	if sha := refs[r]; sha != "" {
		return sha
	}
	return ""
}

func extractCandidateTagVersion(tagName, pluginID string, allowRootSemver bool) (ver string, scoped bool, ok bool) {
	t := strings.TrimSpace(tagName)
	if t == "" {
		return "", false, false
	}
	lowTag := strings.ToLower(t)
	lowID := strings.ToLower(strings.TrimSpace(pluginID))
	if lowID != "" {
		for _, prefix := range []string{lowID + "/", lowID + "-"} {
			if strings.HasPrefix(lowTag, prefix) {
				rest := t[len(prefix):]
				if localPluginSemverRe.MatchString(rest) {
					return stripLeadingV(rest), true, true
				}
			}
		}
	}
	if allowRootSemver && localPluginSemverRe.MatchString(t) {
		return stripLeadingV(t), false, true
	}
	return "", false, false
}

func pickLatestTagForPlugin(tags map[string]string, it *discoveredLocalPlugin, remoteSHA string) (latestVer string, tagSHA string) {
	allowRoot := strings.TrimSpace(it.meta.Subpath) == ""
	curPre := hasSemverPrerelease(it.manifest.Version)

	var bestScopedVer, bestScopedSHA string
	var bestRootVer, bestRootSHA string
	var exactSHAScopedVer, exactSHARootVer string

	consider := func(curBest *string, curBestSHA *string, ver, sha string) {
		if *curBest == "" || isNewerPluginVersion(ver, *curBest) {
			*curBest = ver
			*curBestSHA = sha
		}
	}

	for tagName, sha := range tags {
		ver, scoped, ok := extractCandidateTagVersion(tagName, it.id, allowRoot)
		if !ok {
			continue
		}
		if hasSemverPrerelease(ver) && !curPre {
			continue
		}
		if scoped {
			consider(&bestScopedVer, &bestScopedSHA, ver, sha)
			if remoteSHA != "" && gitCommitMatches(sha, remoteSHA) {
				consider(&exactSHAScopedVer, new(string), ver, sha)
			}
		} else {
			consider(&bestRootVer, &bestRootSHA, ver, sha)
			if remoteSHA != "" && gitCommitMatches(sha, remoteSHA) {
				consider(&exactSHARootVer, new(string), ver, sha)
			}
		}
	}

	if exactSHAScopedVer != "" {
		return exactSHAScopedVer, remoteSHA
	}
	if bestScopedVer != "" {
		return bestScopedVer, bestScopedSHA
	}
	if exactSHARootVer != "" {
		return exactSHARootVer, remoteSHA
	}
	return bestRootVer, bestRootSHA
}

func (m *LocalPluginManager) evaluateLsRemoteForPlugin(it *discoveredLocalPlugin, ref string, refs, tags map[string]string) (latestVer, latestCommit string, updateAvailable, needsSubpathInspect bool) {
	curVer := stripLeadingV(it.manifest.Version)
	remoteSHA := resolveRemoteRefSHA(refs, tags, ref)
	tagVer, _ := pickLatestTagForPlugin(tags, it, remoteSHA)
	isSubpath := normalizePluginSubpath(it.meta.Subpath) != ""

	if tagVer != "" {
		latestVer = tagVer
		if isNewerPluginVersion(tagVer, curVer) {
			updateAvailable = true
		}
	}

	if remoteSHA != "" {
		latestCommit = shortCommitHash(remoteSHA)
		if !isSubpath {
			if isHexCommitHash(it.meta.Commit) {
				if !gitCommitMatches(it.meta.Commit, remoteSHA) {
					updateAvailable = true
				} else if !updateAvailable && latestVer == "" {
					latestVer = curVer
				}
			} else if !updateAvailable && latestVer == "" {
				latestVer = curVer
			}
		} else {
			if updateAvailable {
				// Newer plugin-scoped tag already proves this subpath plugin has an update.
			} else if isHexCommitHash(it.meta.Commit) && gitCommitMatches(it.meta.Commit, remoteSHA) {
				if latestVer == "" {
					latestVer = curVer
				}
			} else {
				// Repo HEAD moved (or installed commit unavailable) with no newer scoped tag:
				// inspect the subpath tree/manifest instead of flagging every sibling plugin.
				needsSubpathInspect = true
			}
		}
	} else if !updateAvailable && latestVer == "" {
		latestVer = curVer
	}
	return latestVer, latestCommit, updateAvailable, needsSubpathInspect
}

func (m *LocalPluginManager) checkLocalSourceReadOnly(ctx context.Context, normSrc string, items []*discoveredLocalPlugin) {
	scanned, scanErr := m.scanStagedManifests(normSrc)
	runGit := m.gitRunner()
	stagedSrc := stagedSourceResult{
		source:      normSrc,
		sourceType:  "local",
		resolvedDir: normSrc,
		commit:      "local directory",
	}
	tctx, cancel := context.WithTimeout(ctx, m.effectiveUpdateCheckTimeout())
	defer cancel()
	if inside, gerr := runGit(tctx, normSrc, "rev-parse", "--is-inside-work-tree"); gerr == nil && strings.TrimSpace(inside) == "true" {
		stagedSrc.isGitRepo = true
		if out, cerr := runGit(tctx, normSrc, "rev-parse", "--short", "HEAD"); cerr == nil && strings.TrimSpace(out) != "" {
			stagedSrc.commit = strings.TrimSpace(out)
		}
		if out, cerr := runGit(tctx, normSrc, "rev-parse", "--show-prefix"); cerr == nil {
			pref := strings.Trim(strings.TrimSpace(out), "/")
			if pref != "" && pref != "." && !filepath.IsAbs(pref) && !hasPathTraversalSegment(pref) {
				stagedSrc.repoSubpath = filepath.ToSlash(filepath.Clean(pref))
			}
		}
	}
	if stagedSrc.repoSubpath != "" {
		for _, st := range scanned {
			st.subpath = joinRepoSubpath(stagedSrc.repoSubpath, st.subpath)
		}
	}

	for _, it := range items {
		st := m.findStagedItemForPlugin(normSrc, it.id, it.meta.Subpath, scanned)
		if st != nil && stagedSrc.repoSubpath != "" && !slices.Contains(scanned, st) {
			st.subpath = joinRepoSubpath(stagedSrc.repoSubpath, st.subpath)
		}
		if st == nil {
			if scanErr != nil {
				m.recordPluginUpdateCheckError(it, scanErr.Error())
			} else {
				m.recordPluginUpdateCheckError(it, fmt.Sprintf("plugin %q not found in local source", it.id))
			}
			continue
		}
		m.populateStagedSubpathState(tctx, stagedSrc, st)
		mf := m.buildPreviewManifest(st, it)
		subCmp := m.buildPluginSubpathCompare(tctx, it, st, stagedSrc)
		hasUpd := pluginHasUpdate(it, &mf, stagedSrc.commit, mf.Diff, subCmp)
		m.recordPluginUpdateCheckResult(it, mf.Version, stagedSrc.commit, hasUpd, subCmp.subpath != "")
	}
}

func (m *LocalPluginManager) checkRemoteSubpathPluginsReadOnly(ctx context.Context, normSrc, ref, remoteSHA string, items []*discoveredLocalPlugin) {
	if len(items) == 0 || ctx.Err() != nil {
		return
	}
	inspectCtx, cancel := context.WithTimeout(ctx, m.effectiveSubpathInspectTimeout())
	defer cancel()

	stagedSrc, err := m.stageSourceReadOnly(inspectCtx, normSrc, ref)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		for _, it := range items {
			m.recordPluginUpdateCheckError(it, err.Error())
		}
		return
	}
	if stagedSrc.tempDir != "" {
		defer os.RemoveAll(stagedSrc.tempDir)
	}

	scanned, scanErr := m.scanStagedManifests(stagedSrc.resolvedDir)
	if stagedSrc.repoSubpath != "" {
		for _, st := range scanned {
			st.subpath = joinRepoSubpath(stagedSrc.repoSubpath, st.subpath)
		}
	}

	latestCommit := strings.TrimSpace(stagedSrc.commit)
	if latestCommit == "" {
		latestCommit = shortCommitHash(remoteSHA)
	}
	for _, it := range items {
		st := m.findStagedItemForPlugin(stagedSrc.resolvedDir, it.id, it.meta.Subpath, scanned)
		if st != nil && stagedSrc.repoSubpath != "" && !slices.Contains(scanned, st) {
			st.subpath = joinRepoSubpath(stagedSrc.repoSubpath, st.subpath)
		}
		if st == nil {
			if scanErr != nil {
				m.recordPluginUpdateCheckError(it, scanErr.Error())
			} else {
				m.recordPluginUpdateCheckError(it, fmt.Sprintf("plugin %q not found in source", it.id))
			}
			continue
		}
		m.populateStagedSubpathState(inspectCtx, stagedSrc, st)
		mf := m.buildPreviewManifest(st, it)
		subCmp := m.buildPluginSubpathCompare(inspectCtx, it, st, stagedSrc)
		hasUpd := pluginHasUpdate(it, &mf, latestCommit, mf.Diff, subCmp)
		m.recordPluginUpdateCheckResult(it, mf.Version, latestCommit, hasUpd, true)
	}
}

func (m *LocalPluginManager) shouldSkipCachedUpdateCheck(it *discoveredLocalPlugin, force bool, now time.Time) bool {
	if force || it == nil {
		return false
	}
	ttl := m.effectiveUpdateCacheTTL()
	m.mu.Lock()
	c, ok := m.updateCache[it.id]
	m.mu.Unlock()
	if !ok || !cachedUpdateMatchesInstalled(c, it) {
		return false
	}
	if c.errMsg == "" {
		return now.Before(c.checkedAt.Add(ttl))
	}
	return now.Before(c.nextAllowedAt)
}

func (m *LocalPluginManager) runPeriodicUpdateLoop(ctx context.Context) {
	defer m.bgWG.Done()
	if m.isPeriodicUpdateDisabled() {
		return
	}
	if delay := m.effectiveUpdateInitialDelay(); delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
	m.CheckUpdatesReadOnly(ctx, false)

	interval := m.effectiveUpdateInterval()
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.CheckUpdatesReadOnly(ctx, false)
		}
	}
}

// CheckUpdatesReadOnly performs a lightweight, strictly read-only version check
// across installed managed plugins using (1) optional remote catalog URL,
// (2) direct read of existing local source manifests, or (3) `git ls-remote`
// against resolved remote repositories. It never mutates files or runs scripts.
func (m *LocalPluginManager) CheckUpdatesReadOnly(ctx context.Context, force bool) {
	if m == nil || ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	if m.updateCheckInFlight {
		m.mu.Unlock()
		return
	}
	m.updateCheckInFlight = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.updateCheckInFlight = false
		m.mu.Unlock()
	}()

	items, _ := m.discover()
	present := make(map[string]bool, len(items))
	for _, it := range items {
		present[it.id] = true
	}
	// Prune stale cache entries for uninstalled plugins.
	m.mu.Lock()
	for id := range m.updateCache {
		if !present[id] {
			delete(m.updateCache, id)
		}
	}
	m.mu.Unlock()

	if len(items) == 0 {
		return
	}

	now := m.now()
	var due []*discoveredLocalPlugin
	for _, it := range items {
		if it.readOnly || it.permError != "" {
			continue
		}
		if m.shouldSkipCachedUpdateCheck(it, force, now) {
			continue
		}
		due = append(due, it)
	}
	if len(due) == 0 {
		return
	}

	catalogEntries, catalogErr, catalogConfigured := m.fetchCatalogEntries(ctx, force)

	type checkGroup struct {
		sourceType string
		normSrc    string
		ref        string
		items      []*discoveredLocalPlugin
	}
	groupsByKey := map[string]*checkGroup{}
	var groupOrder []string

	for _, it := range due {
		if catalogConfigured && catalogEntries != nil {
			if entry, found := catalogEntries[it.id]; found {
				candVer := entry.effectiveVersion()
				hasUpd := false
				if candVer != "" && isNewerPluginVersion(candVer, it.manifest.Version) {
					hasUpd = true
				} else if normalizePluginSubpath(it.meta.Subpath) != "" {
					if entry.SubpathTreeHash != "" && normalizeGitTreeHash(it.meta.SubpathTreeHash) != "" && entry.SubpathTreeHash != normalizeGitTreeHash(it.meta.SubpathTreeHash) {
						hasUpd = true
					}
				} else if entry.Commit != "" && isHexCommitHash(it.meta.Commit) && isHexCommitHash(entry.Commit) && !gitCommitMatches(it.meta.Commit, entry.Commit) {
					hasUpd = true
				}
				if candVer == "" {
					candVer = it.manifest.Version
				}
				m.recordPluginUpdateCheckSuccess(it, candVer, shortCommitHash(entry.Commit), hasUpd)
				continue
			}
		}

		src, ref, _, ok := m.resolvePluginUpdateSource(it)
		if !ok {
			if catalogConfigured && catalogErr != "" {
				m.recordPluginUpdateCheckError(it, catalogErr)
			}
			continue
		}
		srcType, normSrc, verr := validateSourceURLOrPath(src, m.home)
		if verr != nil {
			m.recordPluginUpdateCheckError(it, verr.Error())
			continue
		}
		if err := validateGitRef(ref); err != nil {
			m.recordPluginUpdateCheckError(it, err.Error())
			continue
		}
		// Deduplicate remote `git ls-remote` by repository URL (all refs returned in one call).
		key := srcType + "\x00" + normSrc
		if srcType == "local" {
			key += "\x00" + ref
		}
		grp := groupsByKey[key]
		if grp == nil {
			grp = &checkGroup{
				sourceType: srcType,
				normSrc:    normSrc,
				ref:        ref,
			}
			groupsByKey[key] = grp
			groupOrder = append(groupOrder, key)
		}
		grp.items = append(grp.items, it)
	}

	if len(groupOrder) > 0 {
		runGit := m.runGitFn
		if runGit == nil {
			runGit = pluginRunGitReadOnlyFn
		}
		sem := make(chan struct{}, localPluginUpdateMaxConcurrency)
		var wg sync.WaitGroup
		for _, key := range groupOrder {
			if ctx.Err() != nil {
				break
			}
			grp := groupsByKey[key]
			wg.Add(1)
			go func(g *checkGroup) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					return
				}
				defer func() { <-sem }()

				if g.sourceType == "local" {
					m.checkLocalSourceReadOnly(ctx, g.normSrc, g.items)
					return
				}

				tctx, cancel := context.WithTimeout(ctx, m.effectiveUpdateCheckTimeout())
				defer cancel()
				out, err := runGit(tctx, "", "ls-remote", "--heads", "--tags", "--", g.normSrc)
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					for _, it := range g.items {
						m.recordPluginUpdateCheckError(it, err.Error())
					}
					return
				}
				refs, tags := parseGitLsRemoteOutput(out)
				inspectByRef := map[string][]*discoveredLocalPlugin{}
				inspectRemoteSHA := map[string]string{}
				var inspectRefOrder []string
				for _, it := range g.items {
					_, itemRef, _, _ := m.resolvePluginUpdateSource(it)
					latestVer, latestCommit, hasUpd, needsInspect := m.evaluateLsRemoteForPlugin(it, itemRef, refs, tags)
					if !needsInspect {
						m.recordPluginUpdateCheckSuccess(it, latestVer, latestCommit, hasUpd)
						continue
					}
					remoteSHA := resolveRemoteRefSHA(refs, tags, itemRef)
					if !force && m.reuseInspectedSubpathCache(it, remoteSHA) {
						continue
					}
					if _, seen := inspectByRef[itemRef]; !seen {
						inspectRefOrder = append(inspectRefOrder, itemRef)
						inspectRemoteSHA[itemRef] = remoteSHA
					}
					inspectByRef[itemRef] = append(inspectByRef[itemRef], it)
				}
				for _, refKey := range inspectRefOrder {
					if ctx.Err() != nil {
						return
					}
					m.checkRemoteSubpathPluginsReadOnly(ctx, g.normSrc, refKey, inspectRemoteSHA[refKey], inspectByRef[refKey])
				}
			}(grp)
		}
		wg.Wait()
	}

	if ctx.Err() == nil {
		m.refreshSummaryIfChanged()
	}
}
