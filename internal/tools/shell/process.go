package shell

import (
	"errors"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// maxBufferBytes bounds each captured stream of a running command. A command
// that prints more keeps only the newest output (the head is dropped), so a
// chatty background job cannot grow memory without limit.
const maxBufferBytes = 8 << 20

// outBuf is a concurrency-safe, size-capped output sink. Offsets are absolute
// byte positions in the stream (dropped bytes included), so readers can ask
// for "everything since offset N" even after the head was dropped.
type outBuf struct {
	mu      sync.Mutex
	data    []byte
	dropped int64 // bytes discarded from the head
}

func (b *outBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if len(b.data) > maxBufferBytes {
		// Drop down to 3/4 of the cap so a command printing past the cap
		// does not copy the whole buffer on every write; never start the kept
		// part inside a UTF-8 sequence.
		cut := len(b.data) - maxBufferBytes*3/4
		for cut < len(b.data) && !utf8.RuneStart(b.data[cut]) {
			cut++
		}
		b.data = append([]byte(nil), b.data[cut:]...)
		b.dropped += int64(cut)
	}
	return len(p), nil
}

// String returns everything still held.
func (b *outBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.data)
}

// since returns the output after absolute offset off and the new end offset.
// lost is true when part of the requested range was already dropped. A
// trailing UTF-8 sequence still being written is left for the next read, so
// consecutive reads never split a character.
func (b *outBuf) since(off int64) (text string, end int64, lost bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if off < b.dropped {
		lost = true
		off = b.dropped
	}
	chunk := b.data[off-b.dropped:]
	chunk = chunk[:completeUTF8Prefix(chunk)]
	return string(chunk), off + int64(len(chunk)), lost
}

// completeUTF8Prefix returns the length of p without a trailing, incomplete
// UTF-8 sequence (bytes that are invalid UTF-8 anyway are kept).
func completeUTF8Prefix(p []byte) int {
	for i := len(p) - 1; i >= 0 && i >= len(p)-utf8.UTFMax; i-- {
		if utf8.RuneStart(p[i]) {
			if !utf8.FullRune(p[i:]) {
				return i
			}
			break
		}
	}
	return len(p)
}

// lastLine returns the last non-empty line held (carriage returns from
// progress bars count as line breaks).
func (b *outBuf) lastLine() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return lastNonEmptyLine(string(b.data))
}

func lastNonEmptyLine(s string) string {
	s = strings.TrimRight(s, " \t\r\n")
	if i := strings.LastIndexAny(s, "\r\n"); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}

// Process is a started shell command whose output is captured while it runs.
// It is not tied to any context: the caller decides when to Kill it, which is
// what lets a foreground command be handed to the background without a restart.
type Process struct {
	cmd     *exec.Cmd
	stdout  outBuf
	stderr  outBuf
	started time.Time

	done     chan struct{}
	mu       sync.Mutex
	lastOut  *outBuf // stream written most recently (for LastLine)
	exitCode int
	killed   bool
	ended    time.Time
	// groupGone is set when bash exited with no process left in its group:
	// the group ID may then be reused, so it must never be signalled again.
	groupGone bool
}

// Start runs command with `bash -c` in dir (empty = process CWD). The command
// runs in its own session and process group so Kill also stops the children
// it spawned.
//
// Unlike most I/O functions here it takes no context.Context, deliberately:
// the process must be able to outlive the tool call that started it (moved to
// the background), so its lifetime is managed by Kill, not by a context.
func Start(dir, command string) (*Process, error) {
	p := &Process{started: time.Now(), done: make(chan struct{})}
	cmd := exec.Command("bash", "-c", command)
	cmd.Dir = dir
	// A backgrounded child (`server &`) keeps the pipes open after bash exits;
	// bound how long Wait waits for them once bash has exited.
	cmd.WaitDelay = runWaitDelay
	cmd.Stdout = &trackWriter{p: p, buf: &p.stdout}
	cmd.Stderr = &trackWriter{p: p, buf: &p.stderr}
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p.cmd = cmd
	go p.wait()
	return p, nil
}

// trackWriter forwards to one stream and remembers it as the latest writer.
type trackWriter struct {
	p   *Process
	buf *outBuf
}

func (w *trackWriter) Write(b []byte) (int, error) {
	n, err := w.buf.Write(b)
	if lastNonEmptyLine(string(b)) != "" {
		w.p.mu.Lock()
		w.p.lastOut = w.buf
		w.p.mu.Unlock()
	}
	return n, err
}

func (p *Process) wait() {
	err := p.cmd.Wait()
	code := 0
	switch {
	case err == nil:
	case errors.Is(err, exec.ErrWaitDelay) && p.cmd.ProcessState != nil:
		// bash finished; only a backgrounded child still held the pipes.
		code = p.cmd.ProcessState.ExitCode()
	default:
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode() // -1 when killed by a signal
		} else {
			code = -1
		}
	}
	gone := !groupAlive(p.cmd)
	p.mu.Lock()
	p.exitCode = code
	p.ended = time.Now()
	p.groupGone = gone
	p.mu.Unlock()
	close(p.done)
}

// PID is the process ID of the bash running the command (also its process
// group and session ID).
func (p *Process) PID() int { return p.cmd.Process.Pid }

// Done is closed once the command has exited and its output is collected.
func (p *Process) Done() <-chan struct{} { return p.done }

// Exited reports whether the command has finished.
func (p *Process) Exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// Kill stops the command and every process in its group. Safe to call more
// than once and after the command exited: then it still stops children bash
// left running (`server &`), without marking the finished command as killed.
func (p *Process) Kill() {
	exited := p.Exited()
	p.mu.Lock()
	if !exited {
		p.killed = true
	}
	gone := p.groupGone
	p.mu.Unlock()
	if !gone {
		killProcessGroup(p.cmd)
	}
}

// leftoverAlive reports whether the command has exited but processes it
// started are still running in its group (`server &`). Once the group is
// seen empty it is never checked or signalled again: its ID may be reused.
func (p *Process) leftoverAlive() bool {
	if !p.Exited() {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.groupGone && !groupAlive(p.cmd) {
		p.groupGone = true
	}
	return !p.groupGone
}

// ExitCode is the exit status (-1 when killed or not exited normally). Only
// meaningful after Done is closed.
func (p *Process) ExitCode() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.exitCode
}

// Killed reports whether Kill stopped the command.
func (p *Process) Killed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.killed
}

// Elapsed is the running time so far, or the total once the command exited.
func (p *Process) Elapsed() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.ended.IsZero() {
		return p.ended.Sub(p.started)
	}
	return time.Since(p.started)
}

// Stdout and Stderr return the output captured so far.
func (p *Process) Stdout() string { return p.stdout.String() }
func (p *Process) Stderr() string { return p.stderr.String() }

// LastLine is the last non-empty line the command printed on either stream.
func (p *Process) LastLine() string {
	p.mu.Lock()
	b := p.lastOut
	p.mu.Unlock()
	if b == nil {
		return ""
	}
	return b.lastLine()
}
