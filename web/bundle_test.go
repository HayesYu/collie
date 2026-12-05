package web

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
)

func TestBundleFSCompliance(t *testing.T) {
	t.Parallel()
	if err := fstest.TestFS(FS, "index.html", "app.js", "app.css", "i18n.js", "cache.js", "quota.js", "quota.css", AppJSFiles[0], AppCSSFiles[0]); err != nil {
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
		if !reflect.DeepEqual(disk, manifest) {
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
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	// 1. Every individual web/js/*.js module must pass `node --check` and strict parse.
	for _, rel := range AppJSFiles {
		cmd := exec.Command(nodeBin, "--check", rel)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("node --check web/%s failed: %v\n%s", rel, err, string(out))
		}
	}
	// 2. Assembled bundle must match scripts/web-bundle.cjs byte-for-byte.
	repoRoot := filepath.Join("..")
	checkSync := func(fnName string, want []byte) {
		t.Helper()
		script := `const b = require(process.argv[1]); process.stdout.write(b[process.argv[2]](process.argv[3]));`
		cmd := exec.Command(nodeBin, "-e", script, filepath.Join(repoRoot, "scripts", "web-bundle.cjs"), fnName, repoRoot)
		got, err := cmd.Output()
		if err != nil {
			t.Fatalf("scripts/web-bundle.cjs %s failed: %v", fnName, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("scripts/web-bundle.cjs %s mismatch vs web.FS (%d vs %d bytes)", fnName, len(got), len(want))
		}
	}
	checkSync("readWebAppJS", AppJS())
	checkSync("readWebAppCSS", AppCSS())

	// 3. Served virtual app.js (comment-stripped) must be smaller than source AppJS() and pass `node --check`.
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
	if out, err := exec.Command(nodeBin, "--check", tmpJS).CombinedOutput(); err != nil {
		t.Fatalf("node --check served app.js failed: %v\n%s", err, string(out))
	}
}
