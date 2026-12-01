package collie

import (
	"strings"
	"testing"
)

func TestPickDefaultHubBaseNameTable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		src  defaultNameSources
		want string
	}{
		{
			name: "git user.name wins over everything",
			src: defaultNameSources{
				GitUserName: "Lin Xiao",
				GECOSName:   "Root,Office",
				LoginName:   "root",
				HostName:    "root-box",
			},
			want: "Lin Xiao",
		},
		{
			name: "git empty falls back to GECOS real name before comma",
			src: defaultNameSources{
				GitUserName: "   ",
				GECOSName:   "张三,工程部,北京",
				LoginName:   "root",
				HostName:    "host-1",
			},
			want: "张三",
		},
		{
			name: "git generic falls through GECOS then dot-suffix login",
			src: defaultNameSources{
				GitUserName: "root",
				GECOSName:   "Administrator",
				LoginName:   "lin.xia",
				HostName:    "build-node-42",
			},
			want: "lin",
		},
		{
			name: "generic git and GECOS and login fall back to hostname",
			src: defaultNameSources{
				GitUserName: "admin",
				GECOSName:   "ubuntu",
				LoginName:   "ec2-user",
				HostName:    "build-node-42",
			},
			want: "build-node-42",
		},
		{
			name: "hostname .local suffix trimmed",
			src: defaultNameSources{
				HostName: "xiaoman-mac.local",
			},
			want: "xiaoman-mac",
		},
		{
			name: "macbook family hostname is generic and skipped",
			src: defaultNameSources{
				HostName: "MacBook-Pro.local",
			},
			want: "",
		},
		{
			name: "all sources empty or generic yields empty",
			src: defaultNameSources{
				GitUserName: "USER",
				GECOSName:   "Admin",
				LoginName:   "nobody",
				HostName:    "localhost",
			},
			want: "",
		},
		{
			name: "generic exact match is case-insensitive after trim",
			src: defaultNameSources{
				GitUserName: "  GitHub-Runner  ",
				GECOSName:   "Tester",
				LoginName:   "default",
				HostName:    "guest",
			},
			want: "",
		},
		{
			name: "GECOS comma split trims surrounding spaces",
			src: defaultNameSources{
				GECOSName: "  Grace Hopper, US Navy  ",
				LoginName: "ghopper",
				HostName:  "gh",
			},
			want: "Grace Hopper",
		},
		{
			name: "plain login without dot suffix kept",
			src: defaultNameSources{
				LoginName: "ada",
				HostName:  "ada-box",
			},
			want: "ada",
		},
		{
			name: "multi-dot login is not rewritten",
			src: defaultNameSources{
				LoginName: "foo.bar.baz",
				HostName:  "h",
			},
			want: "foo.bar.baz",
		},
		{
			name: "short numeric dot tag is tidied",
			src: defaultNameSources{
				LoginName: "devbox.01",
				HostName:  "h",
			},
			want: "devbox",
		},
		{
			name: "overlong git name is rune-capped",
			src: defaultNameSources{
				GitUserName: strings.Repeat("长", 30),
			},
			want: strings.Repeat("长", peerDefaultBaseMaxRunes),
		},
		{
			name: "overlong hostname is rune-capped",
			src: defaultNameSources{
				HostName: strings.Repeat("h", 40),
			},
			want: strings.Repeat("h", peerDefaultBaseMaxRunes),
		},
		{
			name: "whitespace-only candidates skipped",
			src: defaultNameSources{
				GitUserName: "\t\n",
				GECOSName:   "  ",
				LoginName:   "\n",
				HostName:    "  ",
			},
			want: "",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := pickDefaultHubBaseName(tc.src)
			if got != tc.want {
				t.Fatalf("pickDefaultHubBaseName(%+v) = %q, want %q", tc.src, got, tc.want)
			}
			if r := []rune(got); len(r) > peerDefaultBaseMaxRunes {
				t.Fatalf("base %q exceeds cap %d runes", got, peerDefaultBaseMaxRunes)
			}
		})
	}
}

func TestFormatDefaultHubDisplayName(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		base string
		want string
	}{
		{name: "CJK name stays compact", base: "林晓", want: "林晓的 Collie"},
		{name: "CJK name with surrounding whitespace", base: "  周远  ", want: "周远的 Collie"},
		{name: "ASCII English name adds space", base: "Lin", want: "Lin 的 Collie"},
		{name: "ASCII lowercase handle adds space", base: "alex", want: "alex 的 Collie"},
		{name: "ASCII multi-word English name adds space", base: "Lin Xiao", want: "Lin Xiao 的 Collie"},
		{name: "ASCII name with whitespace trimmed", base: "  Sam  ", want: "Sam 的 Collie"},
		{name: "numeric ID adds space", base: "dev01", want: "dev01 的 Collie"},
		{name: "pure digits ID adds space", base: "42", want: "42 的 Collie"},
		{name: "hyphenated numeric host adds space", base: "build-node-42", want: "build-node-42 的 Collie"},
		{name: "mixed ASCII then CJK stays compact", base: "Alex林", want: "Alex林的 Collie"},
		{name: "mixed Latin then CJK stays compact", base: "Lin晓", want: "Lin晓的 Collie"},
		{name: "mixed CJK then ASCII letter adds space", base: "小Lin", want: "小Lin 的 Collie"},
		{name: "mixed CJK then ASCII digit adds space", base: "林晓2", want: "林晓2 的 Collie"},
		{name: "mixed CJK then numeric tag adds space", base: "小王01", want: "小王01 的 Collie"},
		{name: "trailing underscore (non-ASCII-alnum) stays compact", base: "foo_bar_", want: "foo_bar_的 Collie"},
		{name: "trailing hyphen (non-ASCII-alnum) stays compact", base: "小王-", want: "小王-的 Collie"},
		{name: "trailing emoji stays compact", base: "小猫🐱", want: "小猫🐱的 Collie"},
		{name: "full-width Latin letter (non-ASCII) stays compact", base: "全角Ａ", want: "全角Ａ的 Collie"},
		{name: "whitespace-only falls back to neutral", base: "   ", want: "我的 Collie"},
		{name: "empty falls back to neutral", base: "", want: "我的 Collie"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := formatDefaultHubDisplayName(tc.base); got != tc.want {
				t.Fatalf("formatDefaultHubDisplayName(%q) = %q, want %q", tc.base, got, tc.want)
			}
		})
	}

	// Full card name must stay within the persisted name cap for both CJK and ASCII max-length bases.
	for _, sample := range []string{
		strings.Repeat("长", peerDefaultBaseMaxRunes),
		strings.Repeat("a", peerDefaultBaseMaxRunes),
	} {
		full := formatDefaultHubDisplayName(sample)
		if len([]rune(full)) > peerHubNameMaxRunes {
			t.Fatalf("full default name %q is %d runes, cap %d", full, len([]rune(full)), peerHubNameMaxRunes)
		}
	}
}

// injectEmptyIdentityProbes forces every external command-backed source to
// empty so resolver tests depend only on the OS fields they set explicitly.
func injectEmptyIdentityProbes(t *testing.T) {
	t.Helper()
	oldLark := larkUserNameRunner
	oldGitName := gitUserNameRunner
	oldGitEmail := gitUserEmailRunner
	larkUserNameRunner = func() string { return "" }
	gitUserNameRunner = func() string { return "" }
	gitUserEmailRunner = func() string { return "" }
	t.Cleanup(func() {
		larkUserNameRunner = oldLark
		gitUserNameRunner = oldGitName
		gitUserEmailRunner = oldGitEmail
	})
}

func TestDefaultHubDisplayNameUsesInjectableGitRunner(t *testing.T) {
	// The orchestrator must consult the injectable git runner and compose the
	// suffix; the lark/email probes are forced empty so the injected git value
	// has deterministic priority.
	injectEmptyIdentityProbes(t)
	gitUserNameRunner = func() string { return "  林晓  " }

	if got := defaultHubDisplayName(); got != "林晓的 Collie" {
		t.Fatalf("defaultHubDisplayName() with CJK git name = %q, want %q", got, "林晓的 Collie")
	}

	gitUserNameRunner = func() string { return "  alex01  " }
	if got := defaultHubDisplayName(); got != "alex01 的 Collie" {
		t.Fatalf("defaultHubDisplayName() with ASCII git name = %q, want %q", got, "alex01 的 Collie")
	}
}

func TestDefaultHubDisplayNameNeverReturnsGenericHostname(t *testing.T) {
	// With all command probes unavailable and the process owner resolvable, the
	// result must be a composed card name (or the neutral fallback) — never a
	// bare generic placeholder like "root" / "localhost".
	injectEmptyIdentityProbes(t)

	got := defaultHubDisplayName()
	if got == "" {
		t.Fatal("defaultHubDisplayName() returned empty")
	}
	if got != "我的 Collie" && !strings.HasSuffix(got, "的 Collie") {
		t.Fatalf("defaultHubDisplayName() = %q, expected a composed card name", got)
	}
	base := strings.TrimSpace(strings.TrimSuffix(got, "的 Collie"))
	if isGenericDefaultHubName(base) {
		t.Fatalf("default name base %q is a generic placeholder", base)
	}
	if len([]rune(got)) > peerHubNameMaxRunes {
		t.Fatalf("default name %q exceeds peerHubNameMaxRunes=%d", got, peerHubNameMaxRunes)
	}
}
