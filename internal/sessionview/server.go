package sessionview

import (
	"embed"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
)

//go:embed web
var webFS embed.FS

// staticFiles are the only embedded files served, with their content types.
var staticFiles = map[string]string{
	"index.html": "text/html; charset=utf-8",
	"app.js":     "text/javascript; charset=utf-8",
	"style.css":  "text/css; charset=utf-8",
}

// imageTypes are the media types an image is served as; a log claiming any
// other type gets application/octet-stream so the browser never renders
// log content as a document.
var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// NewHandler serves the read-only view of the project at cwd: the page and
// the JSON it draws from. It is meant for a loopback listener only and
// refuses requests whose Host is not 127.0.0.1 or localhost, so a web page
// elsewhere cannot reach it through DNS rebinding.
func NewHandler(cwd string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sessions", func(w http.ResponseWriter, _ *http.Request) {
		sessions, err := ListSessions(cwd)
		if err != nil {
			writeError(w, err)
			return
		}
		if sessions == nil {
			sessions = []SessionSummary{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"cwd": cwd, "sessions": sessions})
	})
	mux.HandleFunc("GET /api/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		s, err := LoadSession(cwd, r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s)
	})
	mux.HandleFunc("GET /api/sessions/{id}/image", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		line, err := strconv.Atoi(q.Get("line"))
		if err != nil || q.Get("path") == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "line and path are required"})
			return
		}
		data, mediaType, err := imageBytes(cwd, r.PathValue("id"), q.Get("agent"), line, q.Get("path"))
		if err != nil {
			writeError(w, err)
			return
		}
		if !imageTypes[mediaType] {
			mediaType = "application/octet-stream"
		}
		w.Header().Set("Content-Type", mediaType)
		_, _ = w.Write(data)
	})
	mux.HandleFunc("GET /{$}", static("index.html"))
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent) // no icon; keep the console quiet
	})
	mux.HandleFunc("GET /app.js", static("app.js"))
	mux.HandleFunc("GET /style.css", static("style.css"))
	return guard(mux)
}

// guard applies what every response needs: the security headers, the
// GET/HEAD-only rule and the Host check.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		if !loopbackHost(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden host"})
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// loopbackHost reports whether a Host header names this machine by the two
// names the command prints. The port is not compared.
func loopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(host)
	return host == "127.0.0.1" || host == "localhost"
}

func static(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := webFS.ReadFile("web/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", staticFiles[name])
		_, _ = w.Write(data)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError maps the package's errors to a status: a bad id is the
// caller's mistake, a missing session is 404, anything else is ours. Our
// own failures are reported without their text, which carries file paths.
func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read the session files (permissions?)"})
	}
}
