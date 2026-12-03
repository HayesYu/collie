package collie

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/lihuanyu0w0/collie/web"
)

// readWebBundleFile reads a repository file for tests, assembling modular
// web/js/*.js or web/css/*.css on demand whenever p targets web/app.js or
// web/app.css.
func readWebBundleFile(p string) ([]byte, error) {
	norm := filepath.ToSlash(filepath.Clean(p))
	switch {
	case norm == "web/app.js" || strings.HasSuffix(norm, "/web/app.js"):
		return web.AssembleAppJS(os.DirFS(filepath.Dir(p)))
	case norm == "web/app.css" || strings.HasSuffix(norm, "/web/app.css"):
		return web.AssembleAppCSS(os.DirFS(filepath.Dir(p)))
	default:
		return os.ReadFile(p)
	}
}
