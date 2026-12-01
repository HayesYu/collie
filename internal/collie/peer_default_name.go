package collie

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// First-time Collie card nicknames must read like a real person instead of a
// cold machine/account placeholder. The resolution priority is deliberately
// generic and open-source-safe — every signal comes from standard local
// identity sources and no product or company name is hard-coded:
//
//	1. the public official `lark-cli` (`lark-cli auth status` ->
//	   identities.user.userName), when the executable exists and answers
//	   within a short timeout; missing command / timeout / logged-out all
//	   silently fall through and never block startup;
//	2. `git config --global user.name` (the developer's own chosen name);
//	3. the local part of `git config --global user.email`
//	   (`alice@example.com` -> `alice`), with role-account words filtered;
//	4. the OS account GECOS full name (`user.Current().Name`) then the login
//	   username (`user.Current().Username`), skipping well-known generic
//	   account words AND names that coincide with the git email domain's
//	   principal label (e.g. `alice@acme.com` with OS user `acme` is treated
//	   as a company-generic account and skipped — the heuristic is purely
//	   lexical and works for any domain);
//	5. the short machine hostname as a last resort.
//
// Every candidate is trimmed and rejected when empty or a well-known generic
// account/host word. The result is only used to seed the in-memory
// `peer_hub_name`; a name the user saved manually is persisted together with
// the `peer_hub_name_confirmed` marker and is never regenerated. The web UI
// reads `name_auto` (true while the seed is unconfirmed) to show the
// lightweight first-run rename guidance.

// peerDefaultBaseMaxRunes caps the human-readable base before the product
// suffix is appended, keeping the full card name inside peerHubNameMaxRunes.
const peerDefaultBaseMaxRunes = 24

// defaultIdentityProbeTimeout bounds every external identity probe so a hung
// CLI can never delay hub startup; missing executables fail immediately.
const defaultIdentityProbeTimeout = 1500 * time.Millisecond

// genericDefaultHubNames are placeholders that must never become a public
// Collie card nickname. Matching is case-insensitive exact match on the
// trimmed candidate (the dot-suffix tidy is applied before the check).
var genericDefaultHubNames = map[string]struct{}{
	// Unix / cloud default accounts.
	"root":          {},
	"user":          {},
	"username":      {},
	"admin":         {},
	"administrator": {},
	"ubuntu":        {},
	"debian":        {},
	"centos":        {},
	"fedora":        {},
	"alpine":        {},
	"ec2-user":      {},
	"ec2user":       {},
	"runner":        {},
	"github-runner": {},
	"gitlab-runner": {},
	"developer":     {},
	"dev":           {},
	"localhost":     {},
	"guest":         {},
	"nobody":        {},
	"www-data":      {},
	"system":        {},
	"service":       {},
	"operator":      {},
	"docker":        {},
	"test":          {},
	"testuser":      {},
	"test-user":     {},
	"tester":        {},
	"default":       {},
	// Generic machine / role words commonly used as company-managed login names.
	"work":        {},
	"workstation": {},
	"pc":          {},
	"desktop":     {},
	"laptop":      {},
	"home":        {},
	"server":      {},
	"host":        {},
	"machine":     {},
	"node":        {},
	"build":       {},
	"builder":     {},
	"ci":          {},
	"jenkins":     {},
	"agent":       {},
	"bot":         {},
	"daemon":      {},
	"corp":        {},
	"company":     {},
	"office":      {},
	"staff":       {},
	"employee":    {},
	"macbook":     {},
	"macbook-pro": {},
	"macbookpro":  {},
	"imac":        {},
	"mac-mini":    {},
	"macmini":     {},
	// Role / mailbox local parts (priority 3 candidates).
	"noreply":       {},
	"no-reply":      {},
	"no_reply":      {},
	"donotreply":    {},
	"do-not-reply":  {},
	"mailer":        {},
	"mailer-daemon": {},
	"postmaster":    {},
	"abuse":         {},
	"webmaster":     {},
	"hostmaster":    {},
	"notification":  {},
	"notify":        {},
	"alert":         {},
	"info":          {},
	"support":       {},
	"help":          {},
	"contact":       {},
	"hello":         {},
	// Generic DNS labels that can also surface as an account name.
	"com": {},
	"org": {},
	"net": {},
	"edu": {},
	"gov": {},
	"io":  {},
	"co":  {},
}

// genericDomainLabels are DNS labels that never represent an organization's
// principal name: top-level domains, common generic second-level suffixes and
// mail/host role prefixes. The set is purely lexical infrastructure vocabulary
// and contains no product or company names.
var genericDomainLabels = map[string]struct{}{
	// Common gTLDs / generic suffixes.
	"com": {}, "org": {}, "net": {}, "edu": {}, "gov": {}, "mil": {}, "int": {},
	"io": {}, "co": {}, "cc": {}, "tv": {}, "me": {}, "app": {}, "dev": {},
	"ai": {}, "xyz": {}, "info": {}, "biz": {}, "name": {}, "pro": {},
	"eu": {}, "uk": {}, "us": {}, "cn": {}, "jp": {}, "kr": {}, "sg": {},
	"hk": {}, "tw": {}, "de": {}, "fr": {}, "ru": {}, "br": {}, "in": {},
	"it": {}, "es": {}, "ca": {}, "au": {}, "nz": {}, "nl": {}, "se": {},
	"no": {}, "dk": {}, "fi": {}, "ch": {}, "at": {}, "be": {}, "pl": {},
	"tr": {}, "mx": {}, "ar": {}, "za": {}, "ae": {}, "sa": {}, "il": {},
	"id": {}, "th": {}, "vn": {}, "ph": {}, "my": {}, "eg": {}, "ng": {},
	"pk": {}, "bd": {}, "ir": {}, "ua": {}, "ro": {}, "cz": {}, "hu": {},
	"gr": {}, "pt": {}, "ie": {},
	// Generic second-level suffixes.
	"ac": {}, "gob": {}, "go": {}, "or": {}, "ne": {}, "ed": {}, "nhs": {},
	// Mail / infrastructure host prefixes. (`mx` is already listed above as a
	// country-code TLD; the same lexical token covers the mail-exchanger label.)
	"www": {}, "mail": {}, "email": {}, "smtp": {}, "mta": {},
	"pop": {}, "imap": {}, "ns": {}, "ns1": {}, "ns2": {}, "dns": {},
	"vpn": {}, "portal": {}, "web": {}, "ftp": {}, "api": {}, "gateway": {},
}

// osLoginDotSuffixRe tidies a generic `handle.short-tag` login such as
// `lin.xia` into `lin`. The suffix is restricted to 1–8 letters or digits
// so ordinary dotted words and multi-dot logins are left untouched.
var osLoginDotSuffixRe = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_-]*)\.[A-Za-z0-9]{1,8}$`)

// isGenericDefaultHubName reports whether s is an empty or generic account /
// host placeholder unsuitable as a personal card name.
func isGenericDefaultHubName(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return true
	}
	_, generic := genericDefaultHubNames[s]
	return generic
}

// gecosRealName returns the real-name portion of a GECOS field, which is
// comma-separated (`Full Name,Office,Phone,...`).
func gecosRealName(gecos string) string {
	gecos = strings.TrimSpace(gecos)
	if i := strings.IndexByte(gecos, ','); i >= 0 {
		gecos = strings.TrimSpace(gecos[:i])
	}
	return gecos
}

// tidyOSLoginName keeps a login account readable: trims whitespace and drops
// a short machine-style dot suffix when the prefix is a normal letter-led
// handle. Values without such a suffix are returned unchanged.
func tidyOSLoginName(login string) string {
	s := strings.TrimSpace(login)
	if m := osLoginDotSuffixRe.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return s
}

// cleanHostBaseName trims whitespace and the mDNS `.local` suffix (and a
// trailing dot) from a hostname candidate.
func cleanHostBaseName(host string) string {
	h := strings.TrimSpace(host)
	h = strings.TrimSuffix(h, ".")
	h = strings.TrimSuffix(h, ".local")
	return strings.TrimSpace(h)
}

// capRunes truncates s to at most max runes.
func capRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// compactIdentityToken lowercases s and removes separators (whitespace,
// dots, underscores, hyphens) so lexical variants such as `acme-corp` and
// `acmecorp` can be compared for the domain-collision heuristic.
func compactIdentityToken(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch r {
		case ' ', '\t', '\n', '\r', '.', '_', '-':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// emailLocalPart returns the trimmed local part of an email address (the
// portion before the single @). It returns "" for malformed addresses
// (missing or repeated @, empty local/domain).
func emailLocalPart(email string) string {
	email = strings.TrimSpace(email)
	parts := strings.Split(email, "@")
	if len(parts) != 2 {
		return ""
	}
	local := strings.TrimSpace(parts[0])
	domain := strings.TrimSpace(parts[1])
	if local == "" || domain == "" {
		return ""
	}
	return local
}

// emailDomainLabels returns the lower-cased, dot-split domain labels of an
// email address, ignoring any URI-ish trailing junk.
func emailDomainLabels(email string) []string {
	email = strings.TrimSpace(email)
	at := strings.LastIndexByte(email, '@')
	if at < 0 || at == len(email)-1 {
		return nil
	}
	domain := strings.ToLower(strings.TrimSpace(email[at+1:]))
	if i := strings.IndexAny(domain, "/?#"); i >= 0 {
		domain = domain[:i]
	}
	if domain == "" {
		return nil
	}
	return strings.Split(domain, ".")
}

// emailDomainPrincipals returns the domain labels that can identify an
// organization/team principal: bare two-letter TLDs and the generic
// infrastructure suffix/prefix vocabulary are removed. The result is purely
// lexical and works for any domain without company-specific knowledge.
func emailDomainPrincipals(email string) []string {
	labels := emailDomainLabels(email)
	out := make([]string, 0, len(labels))
	for _, label := range labels {
		label = strings.TrimSpace(label)
		if len(label) < 2 {
			continue
		}
		// Any bare two-letter label is a country-code TLD (e.g. `uk`, `cn`).
		if len(label) == 2 {
			continue
		}
		if _, skip := genericDomainLabels[label]; skip {
			continue
		}
		out = append(out, label)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// nameCollidesWithEmailDomain reports whether a candidate account/real name
// coincides with one of the email domain's principal labels. The comparison
// is case-insensitive and also matches separator-compacted variants, so
// `acme` / `Acme` / `acme-corp`-style lexical overlap is caught while
// unrelated personal handles pass through.
func nameCollidesWithEmailDomain(name, email string) bool {
	name = strings.TrimSpace(name)
	if name == "" || !strings.Contains(email, "@") {
		return false
	}
	principals := emailDomainPrincipals(email)
	if len(principals) == 0 {
		return false
	}
	nameLower := strings.ToLower(name)
	nameCompact := compactIdentityToken(name)
	for _, principal := range principals {
		if nameLower == principal || nameCompact == compactIdentityToken(principal) {
			return true
		}
	}
	return false
}

// larkAuthStatusDoc is the small subset of `lark-cli auth status` JSON that
// seeds the card name. Unknown fields are ignored by encoding/json.
type larkAuthStatusDoc struct {
	Identities struct {
		User struct {
			UserName string `json:"userName"`
		} `json:"user"`
	} `json:"identities"`
}

// parseLarkAuthUserName extracts identities.user.userName from a
// `lark-cli auth status` JSON payload. Malformed JSON or a missing/empty
// field yields "".
func parseLarkAuthUserName(raw []byte) string {
	var doc larkAuthStatusDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ""
	}
	return strings.TrimSpace(doc.Identities.User.UserName)
}

// findLarkCLI locates a runnable public `lark-cli` executable: first via
// PATH lookup, then at the conventional user/local install locations (a
// systemd user service often has a minimal PATH without `~/.local/bin`).
// It returns "" when no executable is present.
func findLarkCLI() string {
	if p, err := exec.LookPath("lark-cli"); err == nil && p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	candidates := []string{
		filepath.Join(home, ".local", "bin", "lark-cli"),
		filepath.Join(home, "bin", "lark-cli"),
		"/usr/local/bin/lark-cli",
		"/usr/bin/lark-cli",
	}
	for _, cand := range candidates {
		fi, err := os.Stat(cand)
		if err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
			continue
		}
		return cand
	}
	return ""
}

// larkUserNameRunner probes the public official lark-cli for the signed-in
// user's display name. It is a package variable so tests can inject
// deterministic values; the production implementation never blocks beyond
// defaultIdentityProbeTimeout and never returns an error to the caller.
var larkUserNameRunner = func() string {
	exe := findLarkCLI()
	if exe == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultIdentityProbeTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "auth", "status").Output()
	if err != nil {
		return ""
	}
	return parseLarkAuthUserName(out)
}

// gitGlobalConfig runs `git config --global <args...>` with a short timeout
// and returns the trimmed stdout, or "" on any failure (missing git, unset
// key, timeout).
func gitGlobalConfig(args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), defaultIdentityProbeTimeout)
	defer cancel()
	cmdArgs := append([]string{"config", "--global"}, args...)
	out, err := exec.CommandContext(ctx, "git", cmdArgs...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// gitUserNameRunner resolves `git config --global user.name`. It is a package
// variable so tests can inject deterministic values without depending on the
// host's git configuration.
var gitUserNameRunner = func() string {
	return gitGlobalConfig("--get", "user.name")
}

// gitUserEmailRunner resolves `git config --global user.email`.
var gitUserEmailRunner = func() string {
	return gitGlobalConfig("--get", "user.email")
}

// currentOSUserNames returns the GECOS real name and login username of the
// process owner. Errors yield empty strings so resolution falls through.
func currentOSUserNames() (gecosName, loginName string) {
	u, err := user.Current()
	if err != nil || u == nil {
		return "", ""
	}
	return u.Name, u.Username
}

// defaultNameSources are the raw identity signals in resolution priority
// order. The pure resolver is table-testable without touching the host.
type defaultNameSources struct {
	LarkUserName string // p1: lark-cli identities.user.userName
	GitUserName  string // p2: git config --global user.name
	GitUserEmail string // p3: git config --global user.email
	GECOSName    string // p4a: OS full name (user.Current().Name)
	LoginName    string // p4b: OS login username (user.Current().Username)
	HostName     string // p5: short machine hostname
}

// resolveDefaultHubBaseName applies the priority chain and returns the first
// usable cleaned candidate (rune-capped) together with the winning tier key
// (useful for tests/diagnostics). It returns ("", "") when every source is
// empty, generic, or collides with the email domain principal.
func resolveDefaultHubBaseName(src defaultNameSources) (base string, tier string) {
	// p1: official lark-cli identity — the task contract says a non-empty
	// userName is adopted as-is (it is the account's verified display name).
	if n := strings.TrimSpace(src.LarkUserName); n != "" {
		return capRunes(n, peerDefaultBaseMaxRunes), "lark"
	}
	// p2: the user's own git display name; only empty/generic values rejected.
	if n := strings.TrimSpace(src.GitUserName); n != "" && !isGenericDefaultHubName(n) {
		return capRunes(n, peerDefaultBaseMaxRunes), "git_name"
	}
	// p3: git email local part, tidied like a login handle and filtered for
	// role accounts and company-domain self-collision.
	if local := emailLocalPart(src.GitUserEmail); local != "" {
		n := tidyOSLoginName(local)
		if n != "" && !isGenericDefaultHubName(n) && !nameCollidesWithEmailDomain(n, src.GitUserEmail) {
			return capRunes(n, peerDefaultBaseMaxRunes), "git_email"
		}
	}
	// p4a: OS GECOS full name (before the first comma).
	if gn := gecosRealName(src.GECOSName); gn != "" {
		gn = strings.TrimSpace(gn)
		if !isGenericDefaultHubName(gn) && !nameCollidesWithEmailDomain(gn, src.GitUserEmail) {
			return capRunes(gn, peerDefaultBaseMaxRunes), "os_gecos"
		}
	}
	// p4b: OS login username with the machine-style dot suffix tidied.
	if ln := tidyOSLoginName(src.LoginName); ln != "" {
		if !isGenericDefaultHubName(ln) && !nameCollidesWithEmailDomain(ln, src.GitUserEmail) {
			return capRunes(ln, peerDefaultBaseMaxRunes), "os_login"
		}
	}
	// p5: short hostname fallback.
	if h := cleanHostBaseName(src.HostName); h != "" && !isGenericDefaultHubName(h) {
		return capRunes(h, peerDefaultBaseMaxRunes), "host"
	}
	return "", ""
}

// pickDefaultHubBaseName is the pure priority resolver returning only the
// chosen base (or "" when every source is unusable).
func pickDefaultHubBaseName(src defaultNameSources) string {
	base, _ := resolveDefaultHubBaseName(src)
	return base
}

// legacyDefaultHubNameSuffix is the older Chinese default card suffix that
// unconfirmed seeds upgrade from silently on startup.
const legacyDefaultHubNameSuffix = "的边牧"

// isASCIIAlnum reports whether r is an ASCII letter (A-Z, a-z) or digit (0-9).
func isASCIIAlnum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

// formatDefaultHubDisplayName appends the product suffix to a resolved base
// name, with a neutral fallback when no identity source yielded anything.
// When base ends with an ASCII letter or digit (e.g. an English name or
// alphanumeric ID), a space is inserted before "的 Collie" ("Lin 的 Collie");
// CJK and other non-ASCII endings stay compact ("林晓的 Collie").
func formatDefaultHubDisplayName(base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		return "我的 Collie"
	}
	last, _ := utf8.DecodeLastRuneInString(base)
	if isASCIIAlnum(last) {
		return base + " 的 Collie"
	}
	return base + "的 Collie"
}

// migrateLegacyDefaultHubName converts an unconfirmed legacy `<prefix>的边牧`
// card nickname to the current `<prefix>的 Collie` / `<prefix> 的 Collie`
// format using the same trailing-character spacing rule (`我的边牧` and bare
// `的边牧` normalize to `我的 Collie`). Returns ("", false) when name does not
// end with the legacy suffix.
func migrateLegacyDefaultHubName(name string) (string, bool) {
	trimmed := strings.TrimSpace(name)
	if !strings.HasSuffix(trimmed, legacyDefaultHubNameSuffix) {
		return "", false
	}
	prefix := strings.TrimSpace(strings.TrimSuffix(trimmed, legacyDefaultHubNameSuffix))
	if prefix == "" || prefix == "我" {
		return "我的 Collie", true
	}
	// Guarantee the migrated name fits inside peerHubNameMaxRunes even for
	// unusually long legacy values (" 的 Collie" is 9 runes).
	maxPrefix := peerHubNameMaxRunes - utf8.RuneCountInString(" 的 Collie")
	prefix = capRunes(prefix, maxPrefix)
	return formatDefaultHubDisplayName(prefix), true
}

// gatherDefaultNameSources collects the external identity probes concurrently
// so the whole chain is bounded by the slowest single probe timeout rather
// than their sum. OS/user and hostname lookups are instantaneous.
func gatherDefaultNameSources() defaultNameSources {
	var src defaultNameSources
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); src.LarkUserName = larkUserNameRunner() }()
	go func() { defer wg.Done(); src.GitUserName = gitUserNameRunner() }()
	go func() { defer wg.Done(); src.GitUserEmail = gitUserEmailRunner() }()
	wg.Wait()
	src.GECOSName, src.LoginName = currentOSUserNames()
	src.HostName, _ = os.Hostname()
	return src
}

// defaultHubDisplayName builds the first-time card nickname from the most
// human-readable available identity source. It is invoked only when no
// persisted custom `peer_hub_name` exists.
func defaultHubDisplayName() string {
	base := pickDefaultHubBaseName(gatherDefaultNameSources())
	return formatDefaultHubDisplayName(base)
}
