package appupdates

import (
	_ "embed"
	"net/http"
)

// Standalone hosts reuse these assets with their existing authentication.
//
//go:embed update_page.html
var updatePage []byte

//go:embed update_page.js
var updateScript []byte

func ServePage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(updatePage)
}
func ServePageScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Write(updateScript)
}
