package collie

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAssistantIdentityFrontendContract pins the restrained custom-nickname /
// avatar feature (#t17083) and the Pals avatar sync (#t17085) across every
// shipped surface: the embedded web app, the generated GitHub Pages demo
// (docs/demo, produced by scripts/demo.sh), the browser-only demo mock
// (scripts/demo/demo.js + its copied docs/demo/demo.js), and the Go route
// wiring. Runtime/security behavior is covered by identity_test.go,
// identity_api_test.go and assistant_avatar_peer_sync_test.go; this test
// guards the static wiring that the isolated-Hub agent-browser verification
// exercises end to end.
func TestAssistantIdentityFrontendContract(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(raw)
	}

	app := read("web/app.js")
	demoApp := read("docs/demo/app.js")
	css := read("web/app.css")
	demoCSS := read("docs/demo/app.css")
	i18n := read("web/i18n.js")
	demoMock := read("scripts/demo/demo.js")
	builtDemoMock := read("docs/demo/demo.js")
	serverGo := read("internal/collie/server.go")
	peerAPI := read("internal/collie/peer_api.go")
	identityGo := read("internal/collie/identity.go")

	// 1) Default mark contract. The exact legacy literal must survive in the
	//    embedded source (msg_group_sep_ui_test pins the raw literal too);
	//    the Pages build rewrites the absolute /icon.svg to a relative path
	//    so the default mark resolves under /collie/demo/.
	if want := `const COLLIE_DEFAULT_ICON_HTML = '<img src="/icon.svg" alt="">';`; !strings.Contains(app, want) {
		t.Fatalf("web/app.js must keep the default border-collie literal %q", want)
	}
	if want := `const COLLIE_DEFAULT_ICON_HTML = '<img src="icon.svg" alt="">';`; !strings.Contains(demoApp, want) {
		t.Fatalf("docs/demo/app.js must rewrite the default icon to relative %q", want)
	}
	if !strings.Contains(read("scripts/demo.sh"), `s#"/icon.svg"#"icon.svg"#g`) {
		t.Fatal("scripts/demo.sh must rewrite quoted \"/icon.svg\" strings for the Pages subpath")
	}

	// 2) Identity API wiring, client-side crop/compress pipeline and the
	//    settings card + Pals surfaces. Every marker must exist in both the
	//    embedded app and the generated demo app (demo.sh only rewrites path
	//    prefixes, never feature code).
	appMarkers := []string{
		`api("/api/identity")`,
		`api("/api/identity", { method: "POST", body: patch })`,
		// Strict bitmap data-URL allowlist (SVG / external URLs never match).
		`/^data:image\/(?:png|jpeg|webp);base64,[A-Za-z0-9+/]+={0,2}$/`,
		`function processAvatarFile(file)`,
		`const side = Math.min(sw, sh);`, // center-crop square
		`canvas.width = IDENTITY_AVATAR_PX`,
		`for (const q of [0.92, 0.85, 0.78, 0.7, 0.6, 0.5, 0.4])`, // WebP quality ladder <= 48KiB
		`accept="image/png,image/jpeg,image/webp"`,
		`id="prefs-identity-card"`,
		`data-identity-act="upload"`,
		`data-identity-act="restore"`,
		`data-identity-act="save-name"`,
		`id="id-name-input"`,
		`id="id-avatar-file"`,
		`id="id-name-cnt"`,
		`collie.banner.workingName`,
		`{ name: identityDisplayName() }`,
		`identityDisplayName()`,
		// Bitmap opt-out of the legacy dark-mode icon invert.
		`class="av-bitmap"`,
		// The sidebar chat-entry icon (#nav-collie) is an assistant surface and
		// must repaint with the custom identity; the top brand marks stay fixed.
		`$("#nav-collie .nav-ico")`,
		`navIco.innerHTML = collieAvatarImgHTML()`,
		// Pals card + list row avatar containers and the quick-entry button.
		`pm-card-id`,
		`pm-card-av`,
		`pm-peer-av`,
		`data-peer-goto-prefs`,
		// The Collie 名片 avatar is the live local identity (same source as
		// chat rows / nav icon), never a stale async peers-draft value.
		`function patchPeerCardAvatar()`,
		`box.innerHTML = collieAvatarImgHTML()`,
		// Boot loaders (fire-and-forget with repaint on arrival).
		"loadIdentity();",
		"loadPeerAvatarMap();",
		// Avatar src is always HTML-escaped before injection.
		`<img src="${esc(src)}" alt=""${avatarIsRasterSrc(src) ? ' class="av-bitmap"' : ""}>`,
		// Peer-note rows resolve the sender pal's synced avatar.
		`function collieRowAvatarHTML(e)`,
		`tone === "peer-note"`,
	}
	for _, want := range appMarkers {
		if !strings.Contains(app, want) {
			t.Errorf("web/app.js missing identity contract marker %q", want)
		}
		if !strings.Contains(demoApp, want) {
			t.Errorf("docs/demo/app.js (generated) missing synced marker %q", want)
		}
	}
	// Regression: patchPeerCardAvatar must not resolve the card mark through
	// the async peers caches with a `||` fallback. After a reset clears
	// peerHubAvatarSrc, a previously opened modal's stale
	// intModalDraft.data.hub_avatar (old custom data URL) would otherwise be
	// resurrected on card reopen while every other surface shows default.
	staleChain := `peerHubAvatarSrc || intModalDraft?.data?.hub_avatar`
	if strings.Contains(app, staleChain) || strings.Contains(demoApp, staleChain) {
		t.Errorf("patchPeerCardAvatar must render collieAvatarImgHTML() directly; stale draft chain %q must be removed", staleChain)
	}

	// 3) i18n keys for the new copy exist in BOTH dictionaries (the parity
	//    test enforces key-set equality for every tx() literal; these pin the
	//    feature's own keys so a rename cannot silently drop one side).
	for _, key := range []string{
		`"identity.cardSub"`,
		`"identity.upload"`,
		`"identity.restoreDefault"`,
		`"identity.saveName"`,
		`"identity.nameLabel"`,
		`"identity.namePlaceholder"`,
		`"identity.nameHint"`,
		`"identity.avatarHint"`,
		`"identity.errBadImage"`,
		`"identity.errImageTooBig"`,
		`"identity.resetToast"`,
		`"identity.nameSavedToast"`,
		`"identity.avatarSavedToast"`,
		`"collie.banner.workingName"`,
		`"peer.cardCustomize"`,
		`"peer.cardCustomizeSub"`,
		`"peer.cardAvatarAria"`,
		`"peer.rowAvatarAlt"`,
	} {
		if n := strings.Count(i18n, key+":"); n != 2 {
			t.Errorf("web/i18n.js key %s must appear once in zh and once in en (got %d)", key, n)
		}
	}

	// 4) CSS contract: new layout classes plus the dark-mode invert opt-out
	//    for bitmap avatars, in both the embedded and demo stylesheets.
	cssMarkers := []string{
		`img.av-bitmap { object-fit: cover; }`,
		`:root:not([data-theme="light"]) .avatar img.av-bitmap,`,
		`:root[data-theme="dark"] .avatar img.av-bitmap,`,
		`:root:not([data-theme="light"]) .nav-ico img.av-bitmap,`,
		`:root[data-theme="dark"] .nav-ico img.av-bitmap { filter: none; }`,
		`.id-card-sub {`,
		`.id-card { display: flex; align-items: flex-start; gap: 22px; padding: 16px; flex-wrap: wrap; }`,
		`.id-av-preview {`,
		`.id-name-input {`,
		`.id-char-cnt.is-over`,
		`@media (max-width: 560px)`,
		`.pm-card-id { display: flex; align-items: center; gap: 12px; width: 100%; min-width: 0; }`,
		`.pm-card-av {`,
		`.pm-card-customize {`,
		`.pm-card-customize-title {`,
		`.pm-card-customize-sub {`,
		`.pm-card-av img:not(.av-bitmap),`,
		`.pm-peer-av img:not(.av-bitmap),`,
		`.pm-peer-av {`,
	}
	for _, want := range cssMarkers {
		if !strings.Contains(css, want) {
			t.Errorf("web/app.css missing identity CSS marker %q", want)
		}
		if !strings.Contains(demoCSS, want) {
			t.Errorf("docs/demo/app.css (generated) missing identity CSS marker %q", want)
		}
	}

	// 5) Demo mock parity: the browser-only demo must answer the identity
	//    endpoints with the real view shape/error codes and seed synced
	//    avatars on the hub card and every demo pal. The route must be
	//    registered before the generic POST {ok:true} fallback (it is an
	//    explicit equality branch earlier in the interceptor).
	demoMarkers := []string{
		`const demoIdentity = {`,
		`name: "阿牧",`,
		`assistant_name: "阿牧",`,
		`assistant_avatar: "avatars/cobalt.png",`,
		`max_name_runes: 32,`,
		`max_avatar_bytes: 65536,`,
		`p === "/api/identity" && method === "GET"`,
		`p === "/api/identity" && method === "POST"`,
		`body.reset === true`,
		`error: "assistant_name_invalid"`,
		`error: "assistant_avatar_invalid"`,
		`hub_avatar: demoIdentity.assistant_avatar`,
		`avatar: "avatars/cobalt.png"`,
		`avatar: "avatars/pine.png"`,
		`avatar: "avatars/plum.png"`,
		`avatar: "avatars/terracotta.png"`,
		`demoAvatarDataRe`,
		`demoAvatarFixtureRe`,
	}
	for _, want := range demoMarkers {
		if !strings.Contains(demoMock, want) {
			t.Errorf("scripts/demo/demo.js missing demo identity marker %q", want)
		}
		if !strings.Contains(builtDemoMock, want) {
			t.Errorf("docs/demo/demo.js (copied by demo.sh) missing demo identity marker %q", want)
		}
	}
	// The identity POST branch must precede the generic POST fallback.
	idPostIdx := strings.Index(demoMock, `p === "/api/identity" && method === "POST"`)
	genericPostIdx := strings.LastIndex(demoMock, `if (method === "POST") return json({ ok: true });`)
	if idPostIdx < 0 || genericPostIdx < 0 || idPostIdx > genericPostIdx {
		t.Fatalf("demo.js /api/identity POST branch (%d) must precede generic POST fallback (%d)", idPostIdx, genericPostIdx)
	}

	// 6) Go route + security constants wiring.
	for _, want := range []string{
		`api("GET /api/identity", s.getIdentity)`,
		`api("POST /api/identity", s.saveIdentity)`,
		`mux.Handle("POST /api/peer/card", s.peerAuth(s.peerCard, peerAuthInbox))`,
		`MaxAssistantNameRunes = 32`,
		`MaxAssistantAvatarBytes = 64 << 10`,
		`image/svg+xml`, // SVG must remain documented/rejected by the sniff gate
	} {
		switch {
		case strings.Contains(want, "api/identity") || strings.Contains(want, "api/peer/card"):
			if !strings.Contains(serverGo, want) && !strings.Contains(peerAPI, want) {
				t.Errorf("Go route wiring missing %q (server.go / peer_api.go)", want)
			}
		case strings.Contains(want, "MaxAssistant"):
			if !strings.Contains(identityGo, want) {
				t.Errorf("identity.go missing constant %q", want)
			}
		default:
			if !strings.Contains(identityGo, want) {
				t.Errorf("identity.go must keep the SVG rejection contract marker %q", want)
			}
		}
	}
}
