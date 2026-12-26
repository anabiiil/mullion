package ui

// Real brand logos for the frameworks, database engines and tools the
// panel names. The SVGs live in logos/ (see logos/LICENSES.md for where
// each came from) and are embedded, so the panel needs no network for
// them. They are shown as <img>, never inlined: an image keeps each
// SVG's gradient and clip ids to itself, and a script inside one could
// not run.
//
// A logo's key is its file name (laravel.svg → "laravel"). Framework
// keys are the detect.Info.Icon values; engine keys are mysql, mariadb,
// postgres, mongo, mssql and redis; tools are phpmyadmin, adminer, caddy and
// frankenphp. logos.js (served beside this file) is what the panel's
// JavaScript uses to turn a key into markup.

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
)

//go:embed logos logos.js
var logoAssets embed.FS

// logoAlias lets a key share another key's mark: SvelteKit's logo is the
// Svelte one.
var logoAlias = map[string]string{
	"sveltekit": "svelte",
}

// logoFileRe is the only file name /logos/ will serve.
var logoFileRe = regexp.MustCompile(`^[a-z0-9-]+\.svg$`)

// logoEntry is one key's record in the catalogue handed to logos.js: the
// file it is drawn from.
type logoEntry struct {
	File string `json:"f"`
}

// logoCatalog maps every logo key (files plus aliases) to its entry.
func logoCatalog() map[string]logoEntry {
	cat := map[string]logoEntry{}
	files, _ := fs.ReadDir(logoAssets, "logos")
	for _, f := range files {
		if !logoFileRe.MatchString(f.Name()) {
			continue
		}
		key := strings.TrimSuffix(f.Name(), ".svg")
		cat[key] = logoEntry{File: key}
	}
	for alias, target := range logoAlias {
		if e, ok := cat[target]; ok {
			cat[alias] = e
		}
	}
	return cat
}

// registerLogoAssets serves logos.js (the catalogue plus the helper
// functions) and the SVG files. Both are same-origin and carry no
// secrets, so no token is needed.
func registerLogoAssets(mux *http.ServeMux) {
	mux.HandleFunc("/logos.js", func(w http.ResponseWriter, r *http.Request) {
		body, err := logoAssets.ReadFile("logos.js")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		cat, _ := json.Marshal(logoCatalog())
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write([]byte("window.MullionLogoData = "))
		w.Write(cat)
		w.Write([]byte(";\n"))
		w.Write(body)
	})
	mux.HandleFunc("/logos/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/logos/")
		if !logoFileRe.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		data, err := logoAssets.ReadFile("logos/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		// The files only change with a new Mullion, and the panel's origin
		// changes with every launch, so a day of caching is safe — and it
		// keeps the images from being re-fetched each time a list repaints.
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Belt and braces: opened on its own, an SVG may not run anything.
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
		w.Write(data)
	})
}
