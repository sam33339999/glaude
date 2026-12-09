package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestViewCmdFlags(t *testing.T) {
	cmd := newViewCmd()
	if cmd.Use != "view" {
		t.Errorf("Use = %q", cmd.Use)
	}
	if f := cmd.Flags().Lookup("port"); f == nil || f.DefValue != "0" {
		t.Errorf("--port = %+v", f)
	}
	if f := cmd.Flags().Lookup("no-open"); f == nil || f.DefValue != "false" {
		t.Errorf("--no-open = %+v", f)
	}
}

func TestViewCmdRegistered(t *testing.T) {
	root := buildRootCmd(false)
	for _, c := range root.Commands() {
		if c.Name() == "view" {
			return
		}
	}
	t.Error("view is not registered on the root command")
}

func TestListenRandomPortTwice(t *testing.T) {
	a, err := listenLocal(0)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := listenLocal(0)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if a.Addr().String() == b.Addr().String() {
		t.Errorf("both listeners got %s", a.Addr())
	}
	for _, ln := range []net.Listener{a, b} {
		if !strings.HasPrefix(ln.Addr().String(), "127.0.0.1:") {
			t.Errorf("listening on %s, want 127.0.0.1 only", ln.Addr())
		}
	}
}

func TestListenPortInUse(t *testing.T) {
	held, err := listenLocal(0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	port := held.Addr().(*net.TCPAddr).Port
	_, err = listenLocal(port)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprint(port)) {
		t.Errorf("err = %v, want one naming port %d", err, port)
	}
}

// syncBuffer lets the test read what runView printed while it still runs.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// startView runs runView in the background and returns its URL, a cancel
// function and the channel its result arrives on.
func startView(t *testing.T, open func(string) error) (url string, out *syncBuffer, cancel context.CancelFunc, done chan error) {
	t.Helper()
	ln, err := listenLocal(0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	out = &syncBuffer{}
	done = make(chan error, 1)
	go func() { done <- runView(ctx, t.TempDir(), ln, open, out) }()
	t.Cleanup(cancel)
	return "http://" + ln.Addr().String() + "/", out, cancel, done
}

func getOK(t *testing.T, url string) {
	t.Helper()
	var lastErr error
	for range 50 {
		resp, err := http.Get(url)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatalf("GET %s: %d", url, resp.StatusCode)
			}
			return
		}
		lastErr = err
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("GET %s: %v", url, lastErr)
}

func TestRunViewServesAndStops(t *testing.T) {
	opened := make(chan string, 1)
	url, out, cancel, done := startView(t, func(u string) error { opened <- u; return nil })
	getOK(t, url+"api/sessions")
	select {
	case got := <-opened:
		if got != url {
			t.Errorf("opened %q, want %q", got, url)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("browser opener was not called")
	}
	if !strings.Contains(out.String(), url) {
		t.Errorf("output %q does not show the URL %s", out.String(), url)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("runView = %v, want nil after cancel", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runView did not stop after cancel")
	}
	if _, err := http.Get(url); err == nil {
		t.Error("server still answers after runView returned")
	}
}

func TestRunViewNoOpen(t *testing.T) {
	url, out, _, _ := startView(t, nil)
	getOK(t, url)
	if !strings.Contains(out.String(), url) {
		t.Errorf("output %q does not show the URL", out.String())
	}
}

func TestRunViewOpenFailureIsNotFatal(t *testing.T) {
	url, out, _, done := startView(t, func(string) error { return errors.New("no browser") })
	getOK(t, url)
	select {
	case err := <-done:
		t.Fatalf("runView returned early: %v", err)
	default:
	}
	if !strings.Contains(out.String(), "no browser") {
		t.Errorf("output %q does not mention the failure", out.String())
	}
}

func TestViewOpenerFollowsNoOpenFlag(t *testing.T) {
	if viewOpener(true) != nil {
		t.Error("--no-open must not open a browser")
	}
	if viewOpener(false) == nil {
		t.Error("without --no-open the browser opener is required")
	}
}
