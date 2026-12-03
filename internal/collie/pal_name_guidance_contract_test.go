package collie

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestPalNameGuidanceFrontendContract pins the first-run name-guidance
// wiring across the embedded web app, stylesheet and bilingual dictionaries,
// and confirms the static demo copy was regenerated with the same keys.
// These are source-level contracts; the agent-browser audit exercises the
// real interaction end to end.
func TestPalNameGuidanceFrontendContract(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		raw, err := readWebBundleFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(raw)
	}

	app := read(filepath.Join("web", "app.js"))
	css := read(filepath.Join("web", "app.css"))
	i18n := read(filepath.Join("web", "i18n.js"))
	demoI18n := read(filepath.Join("docs", "demo", "i18n.js"))

	appMustContain := []string{
		// The hint element rendered inside the Collie card, right after the
		// inline name row.
		`id="peer-name-hint"`,
		`class="pm-name-hint"`,
		// Bilingual keys referenced through tx().
		`tx("peer.nameHint"`,
		`tx("peer.nameHintCta"`,
		`tx("peer.nameGuideToast"`,
		// Patch/nudge helpers and their call sites.
		`function patchPeerNameGuidance()`,
		`function nudgePeerNameHint()`,
		`patchPeerNameGuidance();`,
		`$("#peer-name-hint")?.addEventListener("click", openNameEditor)`,
		// The marker flows into the data signature so refreshes re-patch.
		`pr.name_auto === true ? "1" : "0"`,
		// Copy-invite interception while unconfirmed.
		`if (d.data?.name_auto === true) {`,
		`nudgePeerNameHint();`,
		// First-enable focus flow.
		`focusNameOnce: !!opts.focusName`,
		`openPeerModal("card", { focusName: true, refresh: true })`,
		// Unchanged prefilled seed can still be confirmed via Enter.
		`const nameUnconfirmed = d.data?.name_auto === true;`,
	}
	for _, want := range appMustContain {
		if !strings.Contains(app, want) {
			t.Errorf("web/app.js missing contract fragment: %s", want)
		}
	}

	// The guidance patch must run on every render and after data refresh and
	// after a successful name save (at least three call sites).
	if n := strings.Count(app, "patchPeerNameGuidance();"); n < 3 {
		t.Errorf("patchPeerNameGuidance() call sites = %d, want >= 3", n)
	}

	cssMustContain := []string{
		".pm-name-hint {",
		".pm-name-hint[hidden] { display: none; }",
		".pm-name-hint-ico",
		".pm-name-hint-txt",
		".pm-name-hint-cta",
		".pm-name-hint.is-nudge",
		"@keyframes pm-name-hint-nudge",
		"@media (prefers-reduced-motion: reduce)",
		"@media (max-width: 560px)",
		".pm-inline-name-row.is-name-unconfirmed .pm-inline-name-pencil",
	}
	for _, want := range cssMustContain {
		if !strings.Contains(css, want) {
			t.Errorf("web/app.css missing contract fragment: %s", want)
		}
	}

	i18nMustContain := []string{
		// zh block (terminology contract: peer.* zh copy converges on 狗友)
		`"peer.nameHint": "建议填一个好认的名字，方便狗友认出你"`,
		`"peer.nameHintCta": "去填写"`,
		`"peer.nameGuideToast": "先填个好认的名字吧，狗友更容易认出你"`,
		// en block
		`"peer.nameHint": "Add a name friends will recognize you by"`,
		`"peer.nameHintCta": "Set name"`,
		`"peer.nameGuideToast": "Set a recognizable name first so friends can spot you"`,
	}
	for _, want := range i18nMustContain {
		if !strings.Contains(i18n, want) {
			t.Errorf("web/i18n.js missing bilingual contract: %s", want)
		}
		if !strings.Contains(demoI18n, want) {
			t.Errorf("docs/demo/i18n.js out of sync (run scripts/demo.sh); missing: %s", want)
		}
	}
}
