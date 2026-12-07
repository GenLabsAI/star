package store

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// Download serves a file from the shared directory by the name in the query
// string. The name is joined without containment, so ../ escapes the root.
func Download(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	f, err := os.Open(filepath.Join("/srv/files", name))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer f.Close()
	io.Copy(w, f)
}
