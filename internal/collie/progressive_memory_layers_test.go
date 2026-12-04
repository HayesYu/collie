package collie

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestProgressiveMemoryLayersRouterAndDreamContract(t *testing.T) {
	t.Parallel()

	sp, _, _ := newPendingTestEnv(t)
	sp.bin = "collie"
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("writeRouterFiles: %v", err)
	}

	rb, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
	if err != nil {
		t.Fatalf("read ROUTER.md: %v", err)
	}
	if len(rb) > 12500 {
		t.Fatalf("ROUTER.md exceeded 12500 byte budget: %d", len(rb))
	}
	doc := string(rb)
	if re := regexp.MustCompile(`\{\{[^}]+\}\}`); re.MatchString(doc) {
		t.Fatalf("ROUTER.md has unreplaced placeholders: %v", re.FindAllString(doc, -1))
	}

	memStart := strings.Index(doc, "## Memory\n")
	memEnd := strings.Index(doc, "\n## Tools")
	if memStart < 0 || memEnd <= memStart {
		t.Fatalf("ROUTER.md missing ## Memory section boundaries:\n%s", doc)
	}
	memSection := doc[memStart:memEnd]
	for _, want := range []string{
		"notes/archive/",
		"Progressive L2/L3 loading",
		"notes/<topic>.md",
		"quick-reference card",
		"≤ ~8 KB",
		"list only top-level active notes in `notes/index.md`",
		"notes/archive/<topic>-history.md",
		"end-of-note link",
		"opening archive files only when tracing history",
		"pass `notes/` paths to local workers to read directly",
		"inline needed facts in the brief for remote `--machine` workers",
	} {
		if !strings.Contains(memSection, want) {
			t.Fatalf("ROUTER.md ## Memory missing %q:\n%s", want, memSection)
		}
	}
	negRe := regexp.MustCompile(`(?i)\b(?:never|don't|do not|avoid|cannot|not|omit|excluding|prevent)\b`)
	progIdx := strings.Index(memSection, "Progressive L2/L3 loading:")
	if progIdx < 0 {
		t.Fatalf("ROUTER.md ## Memory missing Progressive L2/L3 loading clause")
	}
	if bad := negRe.FindString(memSection[progIdx:]); bad != "" {
		t.Fatalf("ROUTER.md progressive memory guidance must stay strictly positive (found %q):\n%s", bad, memSection[progIdx:])
	}

	activeMirror := routerInstructionFile(sp.st.Settings.RouterKind)
	mb, err := os.ReadFile(filepath.Join(sp.routerDir(), activeMirror))
	if err != nil {
		t.Fatalf("read %s: %v", activeMirror, err)
	}
	if string(mb) != doc {
		t.Fatalf("%s diverged from ROUTER.md", activeMirror)
	}

	for _, askPerms := range []bool{false, true} {
		dp := renderDreamPrompt("2026-12-04-0400", "collie", 10, "", askPerms)
		if re := regexp.MustCompile(`\{\{[^}]+\}\}`); re.MatchString(dp) {
			t.Fatalf("dreamPrompt(askPerms=%v) has unreplaced placeholders: %v", askPerms, re.FindAllString(dp, -1))
		}
		for _, want := range []string{
			"List only top-level active topic notes in notes/index.md",
			"L2/L3 split with hysteresis",
			"top-level `memory/notes/*.md` topic notes",
			"exceeds ~10 KB",
			"split it by active state vs. history",
			"≤ ~8 KB",
			"reproducible from git, CHANGELOG, `tasks/done/`, or saved reports with a one-line pointer",
			"verbatim as-is into `memory/notes/archive/<topic>-history.md`",
			"one-line archive link at the end",
			"keep `notes/index.md` limited to top-level active topic notes",
			"prune orphan files in `memory/notes/archive/`",
		} {
			if !strings.Contains(dp, want) {
				t.Fatalf("dreamPrompt(askPerms=%v) missing %q:\n%s", askPerms, want, dp)
			}
		}
		r8Start := strings.Index(dp, "\n8. ")
		r8End := strings.Index(dp, "\n\nEnvironment & resource hygiene.")
		if r8Start < 0 || r8End <= r8Start {
			t.Fatalf("dreamPrompt missing rule 8 boundaries")
		}
		if bad := negRe.FindString(dp[r8Start:r8End]); bad != "" {
			t.Fatalf("dreamPrompt rule 8 must stay strictly positive (found %q):\n%s", bad, dp[r8Start:r8End])
		}
	}
}

func TestProgressiveMemoryArchivePathsExcludedFromUpFrontAndLazyLoaded(t *testing.T) {
	t.Parallel()

	sp, _, _ := newPendingTestEnv(t)
	memDir := sp.memDir()
	mustWrite := func(rel, body string) {
		p := filepath.Join(memDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ins := "# Instructions\n- Keep notes concise.\n"
	idx := "# Notes\n- api.md: service endpoints and pitfalls\n"
	card := "# API\nCurrent state only.\nArchive: notes/archive/api-history.md\n"
	hist := "# API History\n" + strings.Repeat("2026-11-01 old experiment log line\n", 400)

	mustWrite("instructions.md", ins)
	mustWrite("notes/index.md", idx)
	mustWrite("notes/api.md", card)
	mustWrite("notes/archive/api-history.md", hist)

	wantUpFront := int64(len(ins) + len(idx))
	if got := sp.upFrontSize(); got != wantUpFront {
		t.Fatalf("upFrontSize() = %d, want %d (must exclude notes/ and notes/archive/)", got, wantUpFront)
	}

	files, _, _ := sp.memSummaryFiles(true)
	var foundArchive *memFile
	for _, f := range files {
		if f.Name == "notes/archive/api-history.md" {
			foundArchive = f
			break
		}
	}
	if foundArchive == nil {
		t.Fatalf("memSummaryFiles did not include notes/archive/api-history.md")
	}
	if !foundArchive.SummaryOnly || foundArchive.Text != "" {
		t.Fatalf("archive file must stay lazy (SummaryOnly=true, empty Text), got %+v", foundArchive)
	}

	abs, norm, legacy, ok := sp.resolveMemoryReadPath("notes/archive/api-history.md")
	if !ok || legacy || norm != "notes/archive/api-history.md" {
		t.Fatalf("resolveMemoryReadPath(archive) = (%q, %q, %v, %v), want ok non-legacy", abs, norm, legacy, ok)
	}
	if raw, err := os.ReadFile(abs); err != nil || string(raw) != hist {
		t.Fatalf("reading resolved archive path failed: err=%v len=%d", err, len(raw))
	}
}
