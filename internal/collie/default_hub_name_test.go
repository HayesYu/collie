package collie

import (
	"strings"
	"testing"
)

func TestPickDefaultHubBaseNameTable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		gitName   string
		gecosName string
		loginName string
		hostName  string
		want      string
	}{
		{
			name:      "git user.name wins over everything",
			gitName:   "Li Huanyu",
			gecosName: "Root,Office",
			loginName: "root",
			hostName:  "root-box",
			want:      "Li Huanyu",
		},
		{
			name:      "git empty falls back to GECOS real name before comma",
			gitName:   "   ",
			gecosName: "张三,工程部,北京",
			loginName: "root",
			hostName:  "host-1",
			want:      "张三",
		},
		{
			name:      "git generic falls through GECOS then dot-suffix login",
			gitName:   "root",
			gecosName: "Administrator",
			loginName: "lihuanyu.0w0",
			hostName:  "build-node-42",
			want:      "lihuanyu",
		},
		{
			name:      "generic git and GECOS and login fall back to hostname",
			gitName:   "admin",
			gecosName: "ubuntu",
			loginName: "ec2-user",
			hostName:  "build-node-42",
			want:      "build-node-42",
		},
		{
			name:      "hostname .local suffix trimmed",
			gitName:   "",
			gecosName: "",
			loginName: "",
			hostName:  "MacBook-Pro.local",
			want:      "MacBook-Pro",
		},
		{
			name:      "all sources empty or generic yields empty",
			gitName:   "USER",
			gecosName: "Admin",
			loginName: "nobody",
			hostName:  "localhost",
			want:      "",
		},
		{
			name:      "generic exact match is case-insensitive after trim",
			gitName:   "  GitHub-Runner  ",
			gecosName: "Tester",
			loginName: "default",
			hostName:  "guest",
			want:      "",
		},
		{
			name:      "GECOS comma split trims surrounding spaces",
			gitName:   "",
			gecosName: "  Grace Hopper, US Navy  ",
			loginName: "ghopper",
			hostName:  "gh",
			want:      "Grace Hopper",
		},
		{
			name:      "plain login without dot suffix kept",
			gitName:   "",
			gecosName: "",
			loginName: "ada",
			hostName:  "ada-box",
			want:      "ada",
		},
		{
			name:      "multi-dot login is not rewritten",
			gitName:   "",
			gecosName: "",
			loginName: "foo.bar.baz",
			hostName:  "h",
			want:      "foo.bar.baz",
		},
		{
			name:      "short numeric dot tag is tidied",
			gitName:   "",
			gecosName: "",
			loginName: "devbox.01",
			hostName:  "h",
			want:      "devbox",
		},
		{
			name:      "overlong git name is rune-capped",
			gitName:   strings.Repeat("长", 30),
			gecosName: "",
			loginName: "",
			hostName:  "",
			want:      strings.Repeat("长", peerDefaultBaseMaxRunes),
		},
		{
			name:      "overlong hostname is rune-capped",
			gitName:   "",
			gecosName: "",
			loginName: "",
			hostName:  strings.Repeat("h", 40),
			want:      strings.Repeat("h", peerDefaultBaseMaxRunes),
		},
		{
			name:      "whitespace-only candidates skipped",
			gitName:   "\t\n",
			gecosName: "  ",
			loginName: "\n",
			hostName:  "  ",
			want:      "",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := pickDefaultHubBaseName(tc.gitName, tc.gecosName, tc.loginName, tc.hostName)
			if got != tc.want {
				t.Fatalf("pickDefaultHubBaseName() = %q, want %q", got, tc.want)
			}
			if r := []rune(got); len(r) > peerDefaultBaseMaxRunes {
				t.Fatalf("base %q exceeds cap %d runes", got, peerDefaultBaseMaxRunes)
			}
		})
	}
}

func TestFormatDefaultHubDisplayName(t *testing.T) {
	t.Parallel()
	if got := formatDefaultHubDisplayName("Li"); got != "Li的边牧" {
		t.Fatalf("format with base = %q", got)
	}
	if got := formatDefaultHubDisplayName("   "); got != "我的 Collie" {
		t.Fatalf("format empty base = %q, want fallback", got)
	}
	if got := formatDefaultHubDisplayName(""); got != "我的 Collie" {
		t.Fatalf("format empty string = %q, want fallback", got)
	}
	// Full card name must stay within the persisted name cap.
	full := formatDefaultHubDisplayName(strings.Repeat("长", peerDefaultBaseMaxRunes))
	if len([]rune(full)) > peerHubNameMaxRunes {
		t.Fatalf("full default name %q is %d runes, cap %d", full, len([]rune(full)), peerHubNameMaxRunes)
	}
}

func TestDefaultHubDisplayNameUsesInjectableGitRunner(t *testing.T) {
	// The orchestrator must consult the injectable git runner and compose the
	// suffix; OS sources are real but the injected git value has priority.
	old := gitUserNameRunner
	gitUserNameRunner = func() string { return "  林晓  " }
	t.Cleanup(func() { gitUserNameRunner = old })

	got := defaultHubDisplayName()
	if got != "林晓的边牧" {
		t.Fatalf("defaultHubDisplayName() with injected git name = %q, want %q", got, "林晓的边牧")
	}
}

func TestDefaultHubDisplayNameNeverReturnsGenericHostname(t *testing.T) {
	// With git unavailable and the process owner resolvable, the result must
	// be a composed card name (or the neutral fallback) — never a bare
	// generic placeholder like "root" / "localhost".
	old := gitUserNameRunner
	gitUserNameRunner = func() string { return "" }
	t.Cleanup(func() { gitUserNameRunner = old })

	got := defaultHubDisplayName()
	if got == "" {
		t.Fatal("defaultHubDisplayName() returned empty")
	}
	if got != "我的 Collie" && !strings.HasSuffix(got, "的边牧") {
		t.Fatalf("defaultHubDisplayName() = %q, expected a composed card name", got)
	}
	base := strings.TrimSuffix(got, "的边牧")
	if isGenericDefaultHubName(base) {
		t.Fatalf("default name base %q is a generic placeholder", base)
	}
	if len([]rune(got)) > peerHubNameMaxRunes {
		t.Fatalf("default name %q exceeds peerHubNameMaxRunes=%d", got, peerHubNameMaxRunes)
	}
}
