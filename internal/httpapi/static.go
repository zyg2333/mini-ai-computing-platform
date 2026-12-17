package httpapi

import (
	"errors"
	"io/fs"
	"net/http"
	"strings"
)

func staticFiles(web fs.FS) http.Handler {
	files := http.FS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Resolve index files explicitly. FileServerFS redirects missing index.html
		// requests and lists directories that have no index.
		name := strings.TrimPrefix(r.URL.Path, "/")
		if strings.HasSuffix(r.URL.Path, "/") {
			name += "index.html"
		}
		if !fs.ValidPath(name) {
			http.NotFound(w, r)
			return
		}
		file, err := files.Open(name)
		if err != nil {
			staticError(w, r, err)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			staticError(w, r, err)
			return
		}
		if !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, info.Name(), info.ModTime(), file)
	})
}

func staticError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		http.NotFound(w, r)
	case errors.Is(err, fs.ErrPermission):
		http.Error(w, "403 Forbidden", http.StatusForbidden)
	default:
		recordError(r, err)
		http.Error(w, "500 Internal Server Error", http.StatusInternalServerError)
	}
}
