package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:dist
//go:embed index.html
var staticFS embed.FS

// Handler returns an http.Handler that serves the embedded web UI.
// If the React build output exists in dist/, it serves that (with xterm.js terminal).
// Otherwise, it falls back to the simple index.html.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Check if React build output exists (look for index.html in dist/)
		distFS, err := fs.Sub(staticFS, "dist")
		if err == nil {
			// Check if dist/index.html exists (React build)
			if f, err := distFS.(fs.ReadFileFS).ReadFile("index.html"); err == nil && len(f) > 0 {
				// Serve from React build
				serveSPA(w, r, distFS)
				return
			}
		}

		// Fallback: serve simple index.html
		sub, err := fs.Sub(staticFS, ".")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		http.FileServer(http.FS(sub)).ServeHTTP(w, r)
	})
}

// serveSPA serves a Single Page Application from the given filesystem.
// It handles client-side routing by serving the correct HTML for each route.
//
// Resolution order:
//  1. Exact file match (e.g. /_next/static/chunks/xxx.js)
//  2. Append .html for extensionless paths (e.g. /login → login.html)
//  3. For dynamic route segments, try parent/_placeholder.html
//     (e.g. /sessions/abc123 → sessions/_placeholder.html)
//  4. Fall back to index.html for unknown SPA routes
func serveSPA(w http.ResponseWriter, r *http.Request, fsys fs.FS) {
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "" {
		path = "index.html"
	}

	// 1. Try exact file match
	f, err := fsys.(fs.ReadFileFS).ReadFile(path)
	if err != nil {
		// 2. For paths without an extension, try appending .html
		if !strings.Contains(path, ".") {
			htmlPath := path + ".html"
			f, err = fsys.(fs.ReadFileFS).ReadFile(htmlPath)
			if err == nil {
				path = htmlPath
			}
		}
	}
	if err != nil {
		// 3. For dynamic routes like /sessions/abc123, try sessions/_placeholder.html
		if strings.Contains(path, "/") && !strings.Contains(path, ".") {
			parts := strings.SplitN(path, "/", 2)
			placeholderPath := parts[0] + "/_placeholder.html"
			f, err = fsys.(fs.ReadFileFS).ReadFile(placeholderPath)
			if err == nil {
				path = placeholderPath
			}
		}
	}
	if err != nil {
		// 4. Fall back to index.html for client-side routing
		f, err = fsys.(fs.ReadFileFS).ReadFile("index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		path = "index.html"
	}

	// Set content type based on extension
	contentType := "text/html; charset=utf-8"
	switch {
	case strings.HasSuffix(path, ".js"):
		contentType = "application/javascript"
	case strings.HasSuffix(path, ".css"):
		contentType = "text/css"
	case strings.HasSuffix(path, ".svg"):
		contentType = "image/svg+xml"
	case strings.HasSuffix(path, ".png"):
		contentType = "image/png"
	case strings.HasSuffix(path, ".ico"):
		contentType = "image/x-icon"
	case strings.HasSuffix(path, ".json"):
		contentType = "application/json"
	case strings.HasSuffix(path, ".wasm"):
		contentType = "application/wasm"
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(f)
}
