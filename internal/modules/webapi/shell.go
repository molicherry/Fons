//go:build fons_web && (linux || windows)

package webapi

import (
	_ "embed"
	"net/http"
	"strings"

	"fons.dev/fons/internal/core"
)

//go:embed index.html
var page string

func (s *Server) shell(w http.ResponseWriter) {
	nonce := core.Identity()
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'nonce-"+nonce+"'; style-src 'self'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	html := strings.NewReplacer("{{nonce}}", nonce, "{{shell}}", s.ui.RuntimeURL("shell.js"), "{{css}}", s.ui.RuntimeURL("theme.css")).Replace(page)
	_, _ = w.Write([]byte(html))
}
