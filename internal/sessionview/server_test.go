package sessionview

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// get performs a request against a handler for cwd with a loopback Host.
func do(t *testing.T, cwd, method, target, host string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	NewHandler(cwd).ServeHTTP(rec, req)
	return rec
}

func get(t *testing.T, cwd, target string) *httptest.ResponseRecorder {
	return do(t, cwd, http.MethodGet, target, "127.0.0.1:1234")
}

func TestAPISessionsEmpty(t *testing.T) {
	cwd := t.TempDir()
	rec := get(t, cwd, "/api/sessions")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"sessions":[]`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	var body struct{ Cwd string }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Cwd != cwd {
		t.Errorf("cwd = %q (%v)", body.Cwd, err)
	}
}

func TestAPISessionAndList(t *testing.T) {
	cwd := t.TempDir()
	writeSession(t, cwd, "s1", userLine(t, "修 bug"), assistantLine("["+textBlock(t, "好")+"]"))
	var list struct{ Sessions []SessionSummary }
	if err := json.Unmarshal(get(t, cwd, "/api/sessions").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Sessions) != 1 || list.Sessions[0].ID != "s1" || list.Sessions[0].Title != "修 bug" {
		t.Fatalf("list = %+v", list)
	}
	rec := get(t, cwd, "/api/sessions/s1")
	var s Session
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil || rec.Code != 200 {
		t.Fatalf("%d %v", rec.Code, err)
	}
	if len(s.Items) != 2 || s.Items[1].Blocks[0].HTML == "" {
		t.Errorf("session = %+v", s)
	}
}

func TestAPISessionNotFound(t *testing.T) {
	rec := get(t, t.TempDir(), "/api/sessions/nope")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestAPISessionInvalidID(t *testing.T) {
	if rec := get(t, t.TempDir(), "/api/sessions/a..b"); rec.Code != 400 {
		t.Errorf("code = %d, want 400", rec.Code)
	}
}

func TestAPIImage(t *testing.T) {
	cwd := t.TempDir()
	png := []byte{0x89, 'P', 'N', 'G'}
	img := func(mt string) string {
		return `{"type":"image","source":{"type":"base64","media_type":"` + mt + `","data":"` + base64.StdEncoding.EncodeToString(png) + `"}}`
	}
	writeSession(t, cwd, "s", msgLineJSON("user", "["+img("image/png")+","+img("text/html")+"]"))
	writeAgent(t, cwd, "s", "w", scMsg("user", "["+img("image/jpeg")+"]"))

	rec := get(t, cwd, "/api/sessions/s/image?line=0&path=0")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || rec.Body.String() != string(png) {
		t.Errorf("png: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := get(t, cwd, "/api/sessions/s/image?line=0&path=1"); rec.Code != 200 || rec.Header().Get("Content-Type") != "application/octet-stream" {
		t.Errorf("text/html image must be served as octet-stream: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := get(t, cwd, "/api/sessions/s/image?line=0&path=0&agent=w"); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("agent image: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for target, want := range map[string]int{
		"/api/sessions/s/image?line=abc&path=0":            400,
		"/api/sessions/s/image?path=0":                     400,
		"/api/sessions/s/image?line=0":                     400,
		"/api/sessions/s/image?line=0&path=0&agent=..%2Fw": 400,
		"/api/sessions/s/image?line=5&path=0":              404,
		"/api/sessions/zz/image?line=0&path=0":             404,
	} {
		if rec := get(t, cwd, target); rec.Code != want {
			t.Errorf("%s: %d, want %d", target, rec.Code, want)
		}
	}
}

func TestHostCheck(t *testing.T) {
	cwd := t.TempDir()
	for host, want := range map[string]int{
		"evil.example:1234":  403,
		"evil.example":       403,
		"127.0.0.1.evil.com": 403,
		"localhost:9":        200,
		"127.0.0.1:1234":     200,
		"127.0.0.1":          200,
		"LOCALHOST:80":       200,
	} {
		if rec := do(t, cwd, http.MethodGet, "/api/sessions", host); rec.Code != want {
			t.Errorf("Host %q: %d, want %d", host, rec.Code, want)
		}
	}
}

func TestMethodNotAllowed(t *testing.T) {
	cwd := t.TempDir()
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions} {
		rec := do(t, cwd, m, "/api/sessions", "127.0.0.1:1")
		if rec.Code != 405 {
			t.Errorf("%s: %d, want 405", m, rec.Code)
		}
	}
	if rec := do(t, cwd, http.MethodHead, "/api/sessions", "127.0.0.1:1"); rec.Code != 200 {
		t.Errorf("HEAD: %d, want 200", rec.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	cwd := t.TempDir()
	for _, target := range []string{"/", "/api/sessions", "/api/sessions/nope", "/missing"} {
		h := get(t, cwd, target).Header()
		if got := h.Get("Content-Security-Policy"); got != "default-src 'self'; img-src 'self'; frame-ancestors 'none'" {
			t.Errorf("%s CSP = %q", target, got)
		}
		if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s nosniff = %q", target, got)
		}
		if got := h.Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
			t.Errorf("%s CORP = %q", target, got)
		}
		if got := h.Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("%s Referrer-Policy = %q", target, got)
		}
		if got := h.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s Cache-Control = %q", target, got)
		}
		if got := h.Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("%s sends CORS header %q", target, got)
		}
	}
	// A refused request carries them too.
	if h := do(t, cwd, http.MethodGet, "/", "evil.example").Header(); h.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("403 response lacks security headers")
	}
}

func TestStaticIndex(t *testing.T) {
	cwd := t.TempDir()
	rec := get(t, cwd, "/")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") || !strings.Contains(rec.Body.String(), "<title>glaude view</title>") {
		t.Errorf("index: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, target := range []string{"/web/index.html", "/server.go", "/api", "/api/nope"} {
		if rec := get(t, cwd, target); rec.Code != 404 {
			t.Errorf("%s: %d, want 404", target, rec.Code)
		}
	}
}

func TestStaticAssetsServedAndSelfContained(t *testing.T) {
	cwd := t.TempDir()
	for target, ct := range map[string]string{"/": "text/html", "/app.js": "text/javascript", "/style.css": "text/css"} {
		rec := get(t, cwd, target)
		if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), ct) {
			t.Fatalf("%s: %d %q", target, rec.Code, rec.Header().Get("Content-Type"))
		}
		body := rec.Body.String()
		// The page must work offline and send nothing anywhere.
		for _, ext := range []string{"http://", "https://", "//cdn", "@import"} {
			if strings.Contains(body, ext) {
				t.Errorf("%s references an external resource (%q)", target, ext)
			}
		}
		if target == "/" {
			// The CSP forbids inline script and style; the page must not rely on them.
			if !strings.Contains(body, `<script src="/app.js"`) || !strings.Contains(body, `href="/style.css"`) {
				t.Errorf("index does not load app.js and style.css")
			}
			if strings.Contains(body, "<style") || strings.Contains(body, "style=\"") || strings.Contains(body, "onclick") {
				t.Errorf("index uses inline style or handlers, which the CSP blocks")
			}
		}
		if target == "/app.js" {
			// Log content reaches the DOM as text. The single exception is the
			// server-rendered markdown of an assistant text block.
			n := 0
			for line := range strings.SplitSeq(body, "\n") {
				for _, sink := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval("} {
					if !strings.Contains(line, sink) {
						continue
					}
					if sink != "innerHTML" || !strings.Contains(line, ".html") {
						t.Errorf("HTML sink outside the markdown line: %s", strings.TrimSpace(line))
					}
					n++
				}
			}
			if n != 1 {
				t.Errorf("innerHTML used on %d lines, want exactly 1", n)
			}
		}
	}
}

func TestAPIControlCharsInIDAreBadRequests(t *testing.T) {
	if rec := get(t, t.TempDir(), "/api/sessions/a%00b"); rec.Code != 400 {
		t.Errorf("code = %d, want 400", rec.Code)
	}
}

// A failure on our side must not hand the file system layout to the page.
func TestAPIInternalErrorHidesPaths(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	cwd := t.TempDir()
	p := writeSession(t, cwd, "locked", userLine(t, "x"))
	if err := os.Chmod(p, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o644) })
	rec := get(t, cwd, "/api/sessions/locked")
	if rec.Code != 500 {
		t.Fatalf("code = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), cwd) || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Errorf("body = %s", rec.Body)
	}
}

func TestFaviconIsQuiet(t *testing.T) {
	if rec := get(t, t.TempDir(), "/favicon.ico"); rec.Code != 204 {
		t.Errorf("code = %d, want 204 (no console error for a missing icon)", rec.Code)
	}
}
