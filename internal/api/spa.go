package api

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// SPAHandler serves the embedded single-page app: real files are served as is,
// everything else (including subdirectories) receives index.html.
// An optional enabled predicate allows dynamically enabling/disabling the web app.
// When disabled, requests return a 404 Not Found JSON error.
func SPAHandler(root fs.FS, enabled ...func() bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(enabled) > 0 && enabled[0] != nil && !enabled[0]() {
			WriteErrorCode(w, r, http.StatusNotFound, "Not found", "not_found")
			return
		}
		if !isSafeMethod(r.Method) {
			WriteError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" {
			if st, err := fs.Stat(root, name); err == nil && !st.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				http.ServeFileFS(w, r, root, name)
				return
			}
			if strings.HasPrefix(name, "assets/") || path.Ext(name) != "" {
				WriteError(w, r, http.StatusNotFound, "Not found")
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, root, "index.html")
	})
}
