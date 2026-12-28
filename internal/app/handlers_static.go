package app

import (
	"chzzk-dock/internal/core"
	"io/fs"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
)

func sendNoCacheBytes(w http.ResponseWriter, content []byte, contentType string) {
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	sendBytes(w, content, contentType)
}

func serveDockPage(w http.ResponseWriter, content []byte) {
	core.SetDockSessionCookie(w)
	w.Header().Set("Content-Security-Policy", mainDockCSP)
	sendNoCacheBytes(w, content, "text/html; charset=utf-8")
}

func (s *Server) handleIndexHtml(w http.ResponseWriter, r *http.Request) {
	serveDockPage(w, s.getRenderedHTML())
}

func (s *Server) handleStatsHtml(w http.ResponseWriter, r *http.Request) {
	serveDockPage(w, s.embeddedStatsHTML)
}

func (s *Server) handleMiniHtml(w http.ResponseWriter, r *http.Request) {
	serveDockPage(w, s.embeddedMiniHTML)
}

func (s *Server) handleAppIconPNG(w http.ResponseWriter, r *http.Request) {
	sendBytes(w, s.embeddedAppIconPNG, "image/png")
}

func (s *Server) handleStaticUI(w http.ResponseWriter, r *http.Request) {
	relPath := strings.TrimPrefix(r.URL.Path, "/ui/")
	if strings.Contains(relPath, "..") {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	cleanRel := filepath.Clean(relPath)
	if cleanRel == "." || cleanRel == "/" {
		http.NotFound(w, r)
		return
	}

	slashPath := "ui/" + filepath.ToSlash(cleanRel)
	if data, err := fs.ReadFile(s.embeddedUI, slashPath); err == nil {
		if slashPath == "ui/main-dock/index.html" {
			data = s.getRenderedHTML()
		}
		if strings.EqualFold(filepath.Ext(cleanRel), ".html") {
			core.SetDockSessionCookie(w)
			w.Header().Set("Content-Security-Policy", mainDockCSP)
		}
		sendStaticAsset(w, cleanRel, data)
		return
	}

	http.NotFound(w, r)
}

func sendStaticAsset(w http.ResponseWriter, path string, data []byte) {
	ctype := mime.TypeByExtension(filepath.Ext(path))
	if ctype == "" {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".css":
			ctype = "text/css; charset=utf-8"
		case ".js":
			ctype = "application/javascript; charset=utf-8"
		case ".html":
			ctype = "text/html; charset=utf-8"
		case ".json":
			ctype = "application/json; charset=utf-8"
		case ".png":
			ctype = "image/png"
		case ".svg":
			ctype = "image/svg+xml"
		default:
			ctype = "application/octet-stream"
		}
	}
	sendNoCacheBytes(w, data, ctype)
}
