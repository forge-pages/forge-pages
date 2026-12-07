package fakeforge

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
)

//go:embed templates/*.html
var templateFS embed.FS

// pages holds the HTML pages (templates/*.html); each page wraps itself in "header" and "footer".
var pages = template.Must(template.ParseFS(templateFS, "templates/*.html"))

// render executes a page into a buffer first, so a template error becomes a 500 instead of half a page.
func render(w http.ResponseWriter, name string, data any) {
	var b bytes.Buffer
	if err := pages.ExecuteTemplate(&b, name, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b.Bytes())
}
