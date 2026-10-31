package api

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const notFoundHTML = `<!DOCTYPE html>
<html>
<head>
<title>404 Not Found</title>
</head>
<body>
<h1>404 Not Found</h1>
<p>The requested URL was not found on this server.</p>
</body>
</html>
`

// SPAHandler serves the embedded single-page app: real files are served as is,
// everything else (including subdirectories) receives index.html.
// An optional enabled predicate allows dynamically enabling/disabling the web app.
// When disabled, browser requests return a standard 404 Not Found HTML page.
func SPAHandler(root fs.FS, enabled ...func() bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(enabled) > 0 && enabled[0] != nil && !enabled[0]() {
			if strings.Contains(r.Header.Get("Accept"), "application/json") && !strings.Contains(r.Header.Get("Accept"), "text/html") {
				WriteErrorCode(w, r, http.StatusNotFound, "Not found", "not_found")
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(notFoundHTML))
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
