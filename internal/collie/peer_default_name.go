package collie

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"strings"
	"time"
)

// First-time Collie card nicknames must read like a real person instead of a
// cold machine hostname. The resolution priority is deliberately generic and
// open-source-safe:
//
//	1. `git config --get user.name` (the developer's own chosen display name)
//	2. the OS account's GECOS real name (before the first comma)
//	3. the OS login username (with a generic machine-style dot suffix tidied)
//	4. the machine hostname (with a trailing `.local` mDNS suffix trimmed)
//
// Every candidate is trimmed and rejected when empty or a well-known generic
// account/host word. The result is only used to seed the persisted
// `peer_hub_name`; a name the user saved manually is never regenerated.

// peerDefaultBaseMaxRunes caps the human-readable base before the product
// suffix is appended, keeping the full card name inside peerHubNameMaxRunes.
const peerDefaultBaseMaxRunes = 24

// genericDefaultHubNames are placeholders that must never become a public
// Collie card nickname. Matching is case-insensitive exact match on the
// trimmed candidate.
var genericDefaultHubNames = map[string]struct{}{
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
	"tester":        {},
	"default":       {},
}

// osLoginDotSuffixRe tidies a generic `handle.short-tag` login such as
// `lihuanyu.0w0` into `lihuanyu`. The suffix is restricted to 1–8 letters or
// digits so ordinary dotted words and multi-dot logins are left untouched.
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

// pickDefaultHubBaseName is the pure, table-testable priority resolver. It
// receives the four raw identity sources in priority order and returns the
// first usable cleaned candidate (rune-capped), or "" when every source is
// empty/generic.
func pickDefaultHubBaseName(gitName, gecosName, loginName, hostName string) string {
	candidates := []string{
		strings.TrimSpace(gitName),
		gecosRealName(gecosName),
		tidyOSLoginName(loginName),
		cleanHostBaseName(hostName),
	}
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if isGenericDefaultHubName(candidate) {
			continue
		}
		return capRunes(candidate, peerDefaultBaseMaxRunes)
	}
	return ""
}

// formatDefaultHubDisplayName appends the product suffix to a resolved base
// name, with a neutral fallback when no identity source yielded anything.
func formatDefaultHubDisplayName(base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		return "我的 Collie"
	}
	return base + "的边牧"
}

// gitUserNameRunner resolves `git config --get user.name`. It is a package
// variable so tests can inject deterministic values without depending on the
// host's git configuration.
var gitUserNameRunner = func() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "config", "--get", "user.name").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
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

// defaultHubDisplayName builds the first-time card nickname from the most
// human-readable available identity source. It is invoked only when no
// persisted custom `peer_hub_name` exists.
func defaultHubDisplayName() string {
	host, _ := os.Hostname()
	gecosName, loginName := currentOSUserNames()
	base := pickDefaultHubBaseName(gitUserNameRunner(), gecosName, loginName, host)
	return formatDefaultHubDisplayName(base)
}
