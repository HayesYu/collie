package web

import (
	"bytes"
	"compress/gzip"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
)

func TestBundleFSCompliance(t *testing.T) {
	t.Parallel()
	if err := fstest.TestFS(FS, "index.html", "app.js", "app.css", "i18n.js", "cache.js", "quota.js", "quota.css", "share-card.js", "share-card.css", AppJSFiles[0], AppCSSFiles[0]); err != nil {
		t.Fatalf("fstest.TestFS(web.FS): %v", err)
	}
}

func TestBundleManifestMatchesEmbeddedDirs(t *testing.T) {
	t.Parallel()
	checkDir := func(dir, ext string, manifest []string) {
		t.Helper()
		entries, err := fs.ReadDir(rawFS, dir)
		if err != nil {
			t.Fatalf("ReadDir(%q): %v", dir, err)
		}
		var disk []string
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ext) {
				continue
			}
			disk = append(disk, dir+"/"+e.Name())
		}
		sort.Strings(disk)
		sortedManifest := append([]string(nil), manifest...)
		sort.Strings(sortedManifest)
		if !reflect.DeepEqual(disk, sortedManifest) {
			t.Fatalf("%s manifest mismatch:\n  manifest=%v\n  embedded=%v", dir, manifest, disk)
		}
	}
	checkDir("js", ".js", AppJSFiles)
	checkDir("css", ".css", AppCSSFiles)

	// Guard against accidentally reintroducing monolith source files in web/.
	for _, legacy := range []string{"app.js", "app.css"} {
		if _, err := os.Stat(legacy); err == nil {
			t.Fatalf("monolith web/%s must not exist on disk; edit web/js/*.js or web/css/*.css instead", legacy)
		}
	}
}

func TestBundleModulesValidJSAndSyncWithNodeHelper(t *testing.T) {
	t.Parallel()
	// 1. Every individual web/js/*.js module must pass `node --check` and strict parse.
	for _, rel := range AppJSFiles {
		if out, err := runNodeCheck(t, "", rel); err != nil {
			t.Fatalf("node --check web/%s failed: %v\n%s", rel, err, string(out))
		}
	}
	// 2. Assembled bundle must match scripts/web-bundle.cjs byte-for-byte.
	repoRoot := filepath.Join("..")
	checkSync := func(fnName string, want []byte) {
		t.Helper()
		script := `const b = require(process.argv[1]); process.stdout.write(b[process.argv[2]](process.argv[3]));`
		got, err := runNodeScriptOutput(t, "", script, filepath.Join(repoRoot, "scripts", "web-bundle.cjs"), fnName, repoRoot)
		if err != nil {
			t.Fatalf("scripts/web-bundle.cjs %s failed: %v", fnName, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("scripts/web-bundle.cjs %s mismatch vs web.FS (%d vs %d bytes)", fnName, len(got), len(want))
		}
	}
	checkSync("readWebAppJS", AppJS())
	checkSync("readWebAppCSS", AppCSS())

	// 3. Served virtual app.js (stripped) must be smaller than source AppJS() and pass `node --check`.
	servedJS, err := FS.ReadFile("app.js")
	if err != nil {
		t.Fatalf("FS.ReadFile(app.js): %v", err)
	}
	if len(servedJS) >= len(AppJS()) {
		t.Fatalf("served app.js (%d B) should be smaller than source AppJS() (%d B)", len(servedJS), len(AppJS()))
	}
	tmpJS := filepath.Join(t.TempDir(), "served-app.js")
	if err := os.WriteFile(tmpJS, servedJS, 0o600); err != nil {
		t.Fatalf("write served-app.js: %v", err)
	}
	if out, err := runNodeCheck(t, "", tmpJS); err != nil {
		t.Fatalf("node --check served app.js failed: %v\n%s", err, string(out))
	}

	// 4. Served virtual app.css (stripped) must be smaller than source AppCSS() while keeping AppCSS() verbatim.
	servedCSS, err := FS.ReadFile("app.css")
	if err != nil {
		t.Fatalf("FS.ReadFile(app.css): %v", err)
	}
	if len(servedCSS) >= len(AppCSS()) {
		t.Fatalf("served app.css (%d B) should be smaller than source AppCSS() (%d B)", len(servedCSS), len(AppCSS()))
	}
	directServedCSS, err := AssembleServedAppCSS(rawFS)
	if err != nil {
		t.Fatalf("AssembleServedAppCSS(rawFS): %v", err)
	}
	if !bytes.Equal(servedCSS, directServedCSS) {
		t.Fatalf("FS.ReadFile(app.css) mismatch vs AssembleServedAppCSS(rawFS)")
	}

	// 5. Served virtual index.html must be smaller than raw index.html and preserve raw-text tags verbatim.
	rawHTML, err := rawFS.ReadFile("index.html")
	if err != nil {
		t.Fatalf("rawFS.ReadFile(index.html): %v", err)
	}
	servedHTML, err := FS.ReadFile("index.html")
	if err != nil {
		t.Fatalf("FS.ReadFile(index.html): %v", err)
	}
	if len(servedHTML) >= len(rawHTML) {
		t.Fatalf("served index.html (%d B) should be smaller than raw index.html (%d B)", len(servedHTML), len(rawHTML))
	}
	if bytes.Contains(servedHTML, []byte("<!--")) {
		t.Fatalf("served index.html should strip HTML comments")
	}
	for _, tag := range []string{"script", "style", "pre", "textarea"} {
		blockRe := regexp.MustCompile(`(?is)<` + tag + `\b[^>]*>(.*?)</` + tag + `>`)
		rawBlocks := blockRe.FindAllSubmatch(rawHTML, -1)
		srvBlocks := blockRe.FindAllSubmatch(servedHTML, -1)
		if len(rawBlocks) != len(srvBlocks) {
			t.Fatalf("served index.html <%s> count = %d, want %d", tag, len(srvBlocks), len(rawBlocks))
		}
		for idx := range rawBlocks {
			if !bytes.Equal(rawBlocks[idx][1], srvBlocks[idx][1]) {
				t.Fatalf("served index.html altered <%s>[%d] inline content", tag, idx)
			}
		}
	}
}

func TestStripJSCommentLinesEdgeCases(t *testing.T) {
	t.Parallel()

	sample := strings.Join([]string{
		"  // standalone comment line",
		"  /* standalone",
		"     multiline block comment */",
		"  const urls = [",
		`    "https://example.com/a//b/*not-comment*/", // double-quoted URL`,
		`    'http://127.0.0.1:7788/x//y/*keep*/', /* trailing block */`,
		`    "escaped \" // still string /* still */",`,
		`    'it\'s // ok /* ok */',`,
		"    \"multi \\\n      indented // keep\",",
		"    \"crlf \\\r\n      indented // keep-crlf\",",
		"  ];",
		"  /* leading inline */ const leadVal = (a, /* mid */ b) => a + b;",
		"  const tpl = `line1 // keep",
		"    indented /* keep */ https://example.org",
		"    \\`escaped\\` \\${notExpr}",
		"    ${ (() => {",
		"      const x = 1; // comment inside template expr",
		"      /* block inside expr */",
		"      return `nested ${x + 2 /* inline */} // keep-nested`;",
		"    })() }`;",
		"  function regexAndDiv(s, obj, a, b, c) {",
		"    const r1 = /https?:\\/\\/example\\.com\\/\\*foo\\*\\//gi; // regex with URL & /*",
		"    const r2 = /[/'\"`*]/g; // char class with slash and quotes",
		"    const r3 = /[\\]/]+/g; // escaped bracket in char class",
		"    let hit = false;",
		"    if (a > 0 && (a + b) / 2 > 0) hit = /https?:\\/\\//.test(s); // cond div + regex",
		"    while (false) /never\\/\\//.test(s);",
		"    const d1 = a / b / c; // chained division",
		"    const d2 = obj.return / 2; // keyword property division",
		"    const d3 = obj?.in / 2; // optional chain keyword property division",
		"    let n = 10;",
		"    const d4 = n++ / 2; // postfix ++ division",
		"    const d5 = [8][0] / 2; // bracket division",
		"    const sum = a+/*no-merge*/+b;",
		"    return { r1: r1.test(s), r2: r2.test('/'), r3: r3.test(']/'), hit, d1, d2, d3, d4, d5, sum };",
		"  }",
		"  function asiMultilineBlock() {",
		"    return /*",
		"      multiline block triggers ASI",
		"    */ 99;",
		"  }",
		"  function inlineReturn() {",
		"    return/*inline*/7;",
		"  }",
		"  class Priv {",
		"    #return = 6;",
		"    half() { return this.#return / 2; /* private field division */ }",
		"  }",
	}, "\n")

	stripped := stripJSCommentLines([]byte(sample))
	outStr := string(stripped)

	// Stripped output must remove all real comments and leading code indentation.
	for _, gone := range []string{
		"standalone comment line",
		"multiline block comment",
		"double-quoted URL",
		"trailing block",
		"comment inside template expr",
		"block inside expr",
		"cond div + regex",
		"chained division",
		"keyword property division",
		"optional chain keyword property division",
		"postfix ++ division",
		"bracket division",
		"no-merge",
		"multiline block triggers ASI",
		"private field division",
	} {
		if strings.Contains(outStr, gone) {
			t.Fatalf("stripped JS still contains comment %q:\n%s", gone, outStr)
		}
	}

	// Stripped output must preserve URLs, literal comments, regexes, and multiline string/template indentation.
	for _, keep := range []string{
		`"https://example.com/a//b/*not-comment*/"`,
		`'http://127.0.0.1:7788/x//y/*keep*/'`,
		"\"multi \\\n      indented // keep\"",
		"\"crlf \\\r\n      indented // keep-crlf\"",
		"    indented /* keep */ https://example.org",
		"// keep-nested",
		`/https?:\/\/example\.com\/\*foo\*\//gi`,
		`/[/'` + "\"`*]/g",
		`/[\]/]+/g`,
		"return 7;",
		"a+ +b;",
	} {
		if !strings.Contains(outStr, keep) {
			t.Fatalf("stripped JS lost literal/token %q:\n%s", keep, outStr)
		}
	}

	// Verify both original and stripped JS pass `node --check` and produce byte-identical runtime JSON.
	tmpDir := t.TempDir()
	origPath := filepath.Join(tmpDir, "orig.js")
	strippedPath := filepath.Join(tmpDir, "stripped.js")
	if err := os.WriteFile(origPath, []byte(sample), 0o600); err != nil {
		t.Fatalf("write orig.js: %v", err)
	}
	if err := os.WriteFile(strippedPath, stripped, 0o600); err != nil {
		t.Fatalf("write stripped.js: %v", err)
	}
	if out, err := runNodeCheck(t, "", strippedPath); err != nil {
		t.Fatalf("node --check stripped JS failed: %v\n%s\n--- stripped ---\n%s", err, string(out), outStr)
	}

	evalDriver := `
const fs = require("fs");
const vm = require("vm");
function run(file) {
  const code = fs.readFileSync(file, "utf8") + "\nJSON.stringify({ urls, tpl, lead: leadVal(3, 4), res: regexAndDiv('https://example.com/*foo*/', { return: 8, in: 6 }, 12, 4, 2), asi: asiMultilineBlock() === undefined, inline: inlineReturn(), priv: new Priv().half() });";
  return vm.runInNewContext(code, {}, { filename: file });
}
const a = run(process.argv[1]);
const b = run(process.argv[2]);
if (a !== b) {
  console.error("MISMATCH:\norig:    " + a + "\nstripped:" + b);
  process.exit(1);
}
process.stdout.write(b);
`
	evalOut, err := runNodeScriptOutput(t, "", evalDriver, origPath, strippedPath)
	if err != nil {
		t.Fatalf("runtime equivalence check failed: %v\n%s", err, string(evalOut))
	}
	if !strings.Contains(string(evalOut), `"asi":true`) || !strings.Contains(string(evalOut), `"inline":7`) || !strings.Contains(string(evalOut), `"priv":3`) {
		t.Fatalf("unexpected runtime evaluation payload: %s", string(evalOut))
	}
}

func TestStripServedCSSEdgeCases(t *testing.T) {
	t.Parallel()

	src := `
/* Top banner comment
   spanning multiple lines */
:root {
  --empty: ;
  --col: 720px;
}

.card > .body {
  width: calc((100% - var(--col)) / 2 + 12px);
  margin: calc(10px /* inline comment */ + 20px) clamp(8px, 2vw + 4px, 24px);
  border: 1px/*token-sep*/solid var(--line);
  content: "/* keep comment */  two  spaces \"quoted\"";
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg'%3E/*keep*/%3C/svg%3E");
  mask-image: url( /assets/icon.svg );
}

.a/*no-descendant*/.b,
#v-collie :is(.re-topic, .re-who) {
  transform: translateX(10px) scale(0.95);
}

@media screen and (min-width: 760px) and (hover: hover) {
  @supports not (selector(:has(*))) {
    .a + .b { color: red; }
  }
}
`
	got := string(stripServedCSS([]byte(src)))

	for _, gone := range []string{"Top banner comment", "inline comment", "token-sep", "no-descendant"} {
		if strings.Contains(got, gone) {
			t.Fatalf("stripped CSS still contains comment %q:\n%s", gone, got)
		}
	}

	for _, want := range []string{
		"--empty: ;",
		"width:calc((100% - var(--col)) / 2 + 12px);",
		"margin:calc(10px + 20px) clamp(8px,2vw + 4px,24px);",
		"border:1px solid var(--line);",
		`content:"/* keep comment */  two  spaces \"quoted\"";`,
		`background-image:url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg'%3E/*keep*/%3C/svg%3E");`,
		"mask-image:url(/assets/icon.svg)}",
		".a.b,#v-collie :is(.re-topic,.re-who){transform:translateX(10px) scale(0.95)}",
		"@media screen and (min-width:760px) and (hover:hover){@supports not (selector(:has(*))){.a + .b{color:red}}}",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("stripped CSS missing expected fragment %q\ngot:\n%s", want, got)
		}
	}
}

func TestStripServedHTMLEdgeCases(t *testing.T) {
	t.Parallel()

	src := strings.Join([]string{
		"<!doctype html>",
		"<html>",
		"  <!-- top comment -->",
		"  <head>",
		"    <style>",
		"      /* keep inline style indent & comment */",
		"      body { margin: 0; }",
		"    </style>",
		"    <script>",
		"      // keep inline script comment & indent",
		"      const x = \"<!-- not an HTML comment -->\";",
		"    </script>",
		"  </head>",
		"  <body>",
		"    <!-- multiline",
		"         comment -->",
		`    <div title="a > b" data-note="<!-- keep attr -->">`,
		"      <span>1 < 2</span><!-- inline comment --><span>3</span>",
		"      <pre>",
		"        keep pre indentation",
		"",
		"        and blank lines",
		"      </pre>",
		"      <textarea>  keep textarea  </textarea>",
		"    </div>",
		"  </body>",
		"</html>",
	}, "\n")

	got := string(stripServedHTML([]byte(src)))

	for _, gone := range []string{"top comment", "multiline\n", "inline comment"} {
		if strings.Contains(got, gone) {
			t.Fatalf("stripped HTML still contains comment %q:\n%s", gone, got)
		}
	}

	for _, want := range []string{
		"      /* keep inline style indent & comment */\n      body { margin: 0; }\n",
		"      // keep inline script comment & indent\n      const x = \"<!-- not an HTML comment -->\";\n",
		`<div title="a > b" data-note="<!-- keep attr -->">`,
		"<span>1 < 2</span><span>3</span>",
		"<pre>\n        keep pre indentation\n\n        and blank lines\n      </pre>",
		"<textarea>  keep textarea  </textarea>",
		"\n<body>\n<div",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("stripped HTML missing expected fragment %q\ngot:\n%s", want, got)
		}
	}
}

func TestDemoScriptSingleSourceOfTruthAndSync(t *testing.T) {
	t.Parallel()
	shBin, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not installed")
	}

	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("filepath.Abs(..): %v", err)
	}
	demoScriptPath := filepath.Join(repoRoot, "scripts", "demo.sh")
	demoScriptBytes, err := os.ReadFile(demoScriptPath)
	if err != nil {
		t.Fatalf("read scripts/demo.sh: %v", err)
	}
	demoScriptSrc := string(demoScriptBytes)

	// 1. scripts/demo.sh must not rely on shell glob sorting for module concatenation.
	for _, forbiddenGlob := range []string{"web/js/*.js", "web/css/*.css"} {
		if strings.Contains(demoScriptSrc, forbiddenGlob) {
			t.Fatalf("scripts/demo.sh must read module order from web/bundle.go instead of shell glob %q", forbiddenGlob)
		}
	}

	parseLines := func(b []byte) []string {
		var out []string
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if s := strings.TrimSpace(line); s != "" {
				out = append(out, s)
			}
		}
		return out
	}

	// 2. scripts/demo.sh manifest resolution must match AppJSFiles / AppCSSFiles exactly.
	for _, tc := range []struct {
		flag string
		want []string
	}{
		{"--list-js", AppJSFiles},
		{"--list-css", AppCSSFiles},
	} {
		cmd := exec.Command(shBin, demoScriptPath, tc.flag)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("sh scripts/demo.sh %s failed: %v\n%s", tc.flag, err, string(out))
		}
		got := parseLines(out)
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("scripts/demo.sh %s mismatch vs web/bundle.go:\n  got =%v\n  want=%v", tc.flag, got, tc.want)
		}
	}

	// 3. Verify scripts/demo.sh preserves non-ASCII order from bundle.go (proving it never re-sorts).
	syntheticManifest := filepath.Join(t.TempDir(), "bundle.go")
	syntheticContent := `package web

var AppJSFiles = []string{
	"js/z-first.js", // trailing comment should be ignored
	"js/06a-before-dash.js",
	"js/06-after-letter.js",
	"js/a-last.js",
}

var AppCSSFiles = []string{
	"css/08-first.css",
	"css/00-second.css",
}
`
	if err := os.WriteFile(syntheticManifest, []byte(syntheticContent), 0o600); err != nil {
		t.Fatalf("write synthetic manifest: %v", err)
	}
	for _, tc := range []struct {
		flag string
		want []string
	}{
		{"--list-js", []string{"js/z-first.js", "js/06a-before-dash.js", "js/06-after-letter.js", "js/a-last.js"}},
		{"--list-css", []string{"css/08-first.css", "css/00-second.css"}},
	} {
		cmd := exec.Command(shBin, demoScriptPath, tc.flag)
		cmd.Env = append(os.Environ(), "COLLIE_BUNDLE_MANIFEST="+syntheticManifest)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("synthetic manifest %s failed: %v\n%s", tc.flag, err, string(out))
		}
		got := parseLines(out)
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("scripts/demo.sh %s re-ordered synthetic manifest:\n  got =%v\n  want=%v", tc.flag, got, tc.want)
		}
	}

	// 4. Execute scripts/demo.sh into an isolated temp dir and verify docs/demo/{app.js,app.css}
	//    have zero drift and follow web/bundle.go order byte-for-byte.
	tmpOut := filepath.Join(t.TempDir(), "demo")
	buildCmd := exec.Command(shBin, demoScriptPath)
	buildCmd.Env = append(os.Environ(), "DEMO_OUT_DIR="+tmpOut)
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("DEMO_OUT_DIR=%s sh scripts/demo.sh failed: %v\n%s", tmpOut, err, string(out))
	}

	for _, rel := range []string{"app.js", "app.css"} {
		built, err := os.ReadFile(filepath.Join(tmpOut, rel))
		if err != nil {
			t.Fatalf("read built %s: %v", rel, err)
		}
		committed, err := os.ReadFile(filepath.Join(repoRoot, "docs", "demo", rel))
		if err != nil {
			t.Fatalf("read docs/demo/%s: %v", rel, err)
		}
		if !bytes.Equal(built, committed) {
			t.Fatalf("docs/demo/%s is out of sync with scripts/demo.sh (%d vs %d bytes); run `sh scripts/demo.sh`", rel, len(committed), len(built))
		}
	}

	builtCSS, err := os.ReadFile(filepath.Join(tmpOut, "app.css"))
	if err != nil {
		t.Fatalf("read built app.css: %v", err)
	}
	if !bytes.HasPrefix(builtCSS, AppCSS()) {
		t.Fatalf("demo app.css does not start with web.AppCSS() byte-for-byte")
	}

	// Verify demo app.js matches web.AppJS() after the documented relative-path rewrites.
	wantDemoJS := AppJS()
	for _, repl := range [][2]string{
		{`src="/icon.svg"`, `src="icon.svg"`},
		{`"/icon.svg"`, `"icon.svg"`},
		{`"/avatars/`, `"avatars/`},
		{`"/vendor/`, `"vendor/`},
		{`"/api/qr?text=`, `"demo-qr.png?text=`},
		{"`/api/qr?text=", "`demo-qr.png?text="},
	} {
		wantDemoJS = bytes.ReplaceAll(wantDemoJS, []byte(repl[0]), []byte(repl[1]))
	}
	builtJS, err := os.ReadFile(filepath.Join(tmpOut, "app.js"))
	if err != nil {
		t.Fatalf("read built app.js: %v", err)
	}
	if !bytes.Equal(builtJS, wantDemoJS) {
		t.Fatalf("demo app.js does not match web.AppJS() + demo path rewrites (%d vs %d bytes)", len(builtJS), len(wantDemoJS))
	}
}

func gzipLen(data []byte) int {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(data)
	_ = zw.Close()
	return buf.Len()
}

func TestServedExtraAssetsStrippedAndEquivalent(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	jsAssets := []string{"i18n.js", "quota.js", "cache.js"}
	var totalRaw, totalServed, totalRawGz, totalServedGz int
	for _, name := range jsAssets {
		raw, err := rawFS.ReadFile(name)
		if err != nil {
			t.Fatalf("rawFS.ReadFile(%s): %v", name, err)
		}
		served, err := FS.ReadFile(name)
		if err != nil {
			t.Fatalf("FS.ReadFile(%s): %v", name, err)
		}
		if len(served) >= len(raw) {
			t.Fatalf("served %s (%d B) must be smaller than raw (%d B)", name, len(served), len(raw))
		}
		fi, err := fs.Stat(FS, name)
		if err != nil || fi.Size() != int64(len(served)) {
			t.Fatalf("Stat(%s) size=%d err=%v, want %d", name, fi.Size(), err, len(served))
		}
		outPath := filepath.Join(tmpDir, "served-"+name)
		if err := os.WriteFile(outPath, served, 0o600); err != nil {
			t.Fatalf("write %s: %v", outPath, err)
		}
		if out, err := runNodeCheck(t, "", outPath); err != nil {
			t.Fatalf("node --check served %s failed: %v\n%s", name, err, string(out))
		}
		rawGz, srvGz := gzipLen(raw), gzipLen(served)
		totalRaw += len(raw)
		totalServed += len(served)
		totalRawGz += rawGz
		totalServedGz += srvGz
		t.Logf("asset %-10s raw=%dB -> %dB (-%.1f%%) | gz=%dB -> %dB (-%.1f%%)",
			name, len(raw), len(served), float64(len(raw)-len(served))*100/float64(len(raw)),
			rawGz, srvGz, float64(rawGz-srvGz)*100/float64(rawGz))
	}

	// Verify stripped i18n.js produces 100% byte-identical translation dictionaries and runtime behavior.
	rawI18nPath := filepath.Join(tmpDir, "raw-i18n.js")
	rawI18n, _ := rawFS.ReadFile("i18n.js")
	if err := os.WriteFile(rawI18nPath, rawI18n, 0o600); err != nil {
		t.Fatalf("write raw-i18n.js: %v", err)
	}
	i18nEquivDriver := `
const fs = require("fs");
const vm = require("vm");
function loadDict(file) {
  const ctx = {
    window: null,
    document: { documentElement: { lang: "", dataset: {}, setAttribute() {} }, querySelectorAll: () => [] },
    localStorage: { getItem: () => null, setItem() {} },
    navigator: { language: "zh-CN", languages: ["zh-CN"] },
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;
  vm.runInNewContext(fs.readFileSync(file, "utf8"), ctx, { filename: file });
  const I = ctx.CollieI18n;
  if (!I || !I.D || !I.D.zh || !I.D.en) throw new Error("missing CollieI18n in " + file);
  return JSON.stringify({ zh: I.D.zh, en: I.D.en, sampleZh: I.t("common.cancel"), sampleEn: I.D.en["common.cancel"] });
}
const a = loadDict(process.argv[1]);
const b = loadDict(process.argv[2]);
if (a !== b) {
  console.error("i18n mismatch");
  process.exit(1);
}
process.stdout.write("OK:" + a.length);
`
	if out, err := runNodeScriptOutput(t, "", i18nEquivDriver, rawI18nPath, filepath.Join(tmpDir, "served-i18n.js")); err != nil {
		t.Fatalf("i18n.js runtime equivalence failed: %v\n%s", err, string(out))
	}

	// Verify stripped quota.css is smaller, comment-free, and preserves key rules.
	rawQCSS, err := rawFS.ReadFile("quota.css")
	if err != nil {
		t.Fatalf("rawFS.ReadFile(quota.css): %v", err)
	}
	srvQCSS, err := FS.ReadFile("quota.css")
	if err != nil {
		t.Fatalf("FS.ReadFile(quota.css): %v", err)
	}
	if len(srvQCSS) >= len(rawQCSS) {
		t.Fatalf("served quota.css (%d B) must be smaller than raw (%d B)", len(srvQCSS), len(rawQCSS))
	}
	if bytes.Contains(srvQCSS, []byte("/*")) {
		t.Fatalf("served quota.css must strip CSS block comments")
	}
	rawQGz, srvQGz := gzipLen(rawQCSS), gzipLen(srvQCSS)
	totalRaw += len(rawQCSS)
	totalServed += len(srvQCSS)
	totalRawGz += rawQGz
	totalServedGz += srvQGz
	t.Logf("asset %-10s raw=%dB -> %dB (-%.1f%%) | gz=%dB -> %dB (-%.1f%%)",
		"quota.css", len(rawQCSS), len(srvQCSS), float64(len(rawQCSS)-len(srvQCSS))*100/float64(len(rawQCSS)),
		rawQGz, srvQGz, float64(rawQGz-srvQGz)*100/float64(rawQGz))
	t.Logf("TOTAL 4 assets   raw=%dB -> %dB (-%.1f%%) | gz=%dB -> %dB (-%.1f%%)",
		totalRaw, totalServed, float64(totalRaw-totalServed)*100/float64(totalRaw),
		totalRawGz, totalServedGz, float64(totalRawGz-totalServedGz)*100/float64(totalRawGz))
}
