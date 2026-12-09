package shell_test

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tunsuy/glaude/internal/tools"
	"github.com/tunsuy/glaude/internal/tools/shell"
)

var jobIDPattern = regexp.MustCompile(`bash_\d+`)

func jobIDIn(t *testing.T, s string) string {
	t.Helper()
	id := jobIDPattern.FindString(s)
	if id == "" {
		t.Fatalf("no job ID in %q", s)
	}
	return id
}

// noticeRecorder installs a notifier on shell.Jobs for one test.
type noticeRecorder struct {
	mu      sync.Mutex
	notices []shell.JobNotice
	got     chan struct{}
}

func recordNotices(t *testing.T) *noticeRecorder {
	t.Helper()
	r := &noticeRecorder{got: make(chan struct{}, 16)}
	shell.Jobs.SetNotifier(func(n shell.JobNotice) {
		r.mu.Lock()
		r.notices = append(r.notices, n)
		r.mu.Unlock()
		r.got <- struct{}{}
	})
	t.Cleanup(func() {
		shell.Jobs.KillAll()
		shell.Jobs.SetNotifier(nil)
	})
	return r
}

func (r *noticeRecorder) wait(t *testing.T, id string) shell.JobNotice {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		r.mu.Lock()
		for _, n := range r.notices {
			if n.ID == id {
				r.mu.Unlock()
				return n
			}
		}
		r.mu.Unlock()
		select {
		case <-r.got:
		case <-deadline:
			t.Fatalf("no notice for %s", id)
		}
	}
}

func callTool(t *testing.T, tool tools.Tool, in any, uctx *tools.UseContext) *tools.Result {
	t.Helper()
	raw, _ := json.Marshal(in)
	res, err := tool.Call(raw, uctx, nil)
	if err != nil {
		t.Fatalf("%s: %v", tool.Name(), err)
	}
	return res
}

func TestBash_RunInBackground_ReturnsAtOnceAndNotifies(t *testing.T) {
	rec := recordNotices(t)
	start := time.Now()
	res := callTool(t, shell.BashTool, shell.BashInput{Command: "sleep 0.3; echo done", RunInBackground: true},
		&tools.UseContext{AgentID: "aworker-1"})
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("run_in_background must return at once, took %v", time.Since(start))
	}
	id := jobIDIn(t, res.Content.(string))

	n := rec.wait(t, id)
	if n.Status != shell.JobCompleted || n.ExitCode != 0 {
		t.Errorf("notice = %+v, want completed exit 0", n)
	}
	if n.AgentID != "aworker-1" {
		t.Errorf("notice must carry the starting agent, got %q", n.AgentID)
	}
	if !strings.Contains(n.OutputTail, "done") {
		t.Errorf("notice must carry the output tail, got %q", n.OutputTail)
	}
	text := shell.FormatJobNotice(n)
	for _, want := range []string{"<bash-notification>", "<shell-id>" + id + "</shell-id>", "<status>completed</status>", "<exit-code>0</exit-code>", "BashOutput"} {
		if !strings.Contains(text, want) {
			t.Errorf("formatted notice missing %q:\n%s", want, text)
		}
	}
}

func TestBash_FailedJobReportsExitCode(t *testing.T) {
	rec := recordNotices(t)
	res := callTool(t, shell.BashTool, shell.BashInput{Command: "echo oops >&2; exit 4", RunInBackground: true}, nil)
	n := rec.wait(t, jobIDIn(t, res.Content.(string)))
	if n.Status != shell.JobFailed || n.ExitCode != 4 {
		t.Errorf("notice = %+v, want failed exit 4", n)
	}
}

func TestBashOutput_ReadsOnlyNewOutput(t *testing.T) {
	rec := recordNotices(t)
	res := callTool(t, shell.BashTool, shell.BashInput{Command: "echo one; sleep 0.3; echo two", RunInBackground: true}, nil)
	id := jobIDIn(t, res.Content.(string))

	deadline := time.Now().Add(2 * time.Second)
	var first string
	for time.Now().Before(deadline) {
		first = callTool(t, shell.BashOutputTool, shell.BashOutputInput{BashID: id}, nil).Content.(string)
		if strings.Contains(first, "one") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(first, "<status>running</status>") || !strings.Contains(first, "one") {
		t.Fatalf("first read = %q", first)
	}

	rec.wait(t, id)
	second := callTool(t, shell.BashOutputTool, shell.BashOutputInput{BashID: id}, nil).Content.(string)
	if strings.Contains(second, "one") || !strings.Contains(second, "two") {
		t.Errorf("second read must hold only new output, got %q", second)
	}
	if !strings.Contains(second, "<status>completed</status>") || !strings.Contains(second, "<exit-code>0</exit-code>") {
		t.Errorf("second read must report completion, got %q", second)
	}
	third := callTool(t, shell.BashOutputTool, shell.BashOutputInput{BashID: id}, nil).Content.(string)
	if !strings.Contains(third, "no new output") {
		t.Errorf("third read = %q", third)
	}
}

func TestBashOutput_UnknownIDListsJobs(t *testing.T) {
	recordNotices(t)
	res := callTool(t, shell.BashOutputTool, shell.BashOutputInput{BashID: "bash_999999"}, nil)
	if !res.IsError || !strings.Contains(res.Content.(string), "bash_999999") {
		t.Errorf("unknown ID must be an error naming it, got %+v", res)
	}
}

func TestKillShell_StopsJobAndChildren(t *testing.T) {
	rec := recordNotices(t)
	res := callTool(t, shell.BashTool, shell.BashInput{Command: "sleep 30 & sleep 30; wait", RunInBackground: true}, nil)
	id := jobIDIn(t, res.Content.(string))

	start := time.Now()
	kill := callTool(t, shell.KillShellTool, shell.KillShellInput{ShellID: id}, nil)
	if kill.IsError || !strings.Contains(kill.Content.(string), "Stopped") {
		t.Fatalf("KillShell = %+v", kill)
	}
	job, _ := shell.Jobs.Get(id)
	if job.Status() != shell.JobKilled {
		t.Errorf("status = %s, want killed", job.Status())
	}
	// A job stopped on request sends no notice: it would only start a turn
	// to say what the model already knows.
	time.Sleep(100 * time.Millisecond)
	rec.mu.Lock()
	n := len(rec.notices)
	rec.mu.Unlock()
	if n != 0 {
		t.Errorf("KillShell must not trigger a completion notice, got %d", n)
	}
	// Both sleeps are in the job's process group; if a child survived and
	// held the pipe, Done would wait for WaitDelay at most — still fast.
	if time.Since(start) > 2*time.Second {
		t.Errorf("kill took %v", time.Since(start))
	}
	again := callTool(t, shell.KillShellTool, shell.KillShellInput{ShellID: id}, nil)
	if !strings.Contains(again.Content.(string), "already finished") {
		t.Errorf("second kill = %q", again.Content)
	}
}

func TestBash_ProgressTicks(t *testing.T) {
	defer shell.SetProgressInterval(20 * time.Millisecond)()
	in, _ := json.Marshal(shell.BashInput{Command: "echo step-1; sleep 0.2; echo step-2; sleep 0.2"})
	var mu sync.Mutex
	var ticks []tools.ToolProgress
	res, err := shell.BashTool.Call(in, nil, func(data any) {
		if p, ok := data.(tools.ToolProgress); ok {
			mu.Lock()
			ticks = append(ticks, p)
			mu.Unlock()
		}
	})
	if err != nil || res.IsError {
		t.Fatalf("call: %v %+v", err, res)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ticks) < 3 {
		t.Fatalf("expected several progress ticks, got %d", len(ticks))
	}
	var sawStep1, sawStep2 bool
	for _, p := range ticks {
		sawStep1 = sawStep1 || p.Detail == "step-1"
		sawStep2 = sawStep2 || p.Detail == "step-2"
	}
	if !sawStep1 || !sawStep2 {
		t.Errorf("progress must carry the latest output line, got %+v", ticks)
	}
	if ticks[len(ticks)-1].Elapsed < ticks[0].Elapsed {
		t.Error("elapsed must grow")
	}
}

func TestBash_CanceledContextKills(t *testing.T) {
	recordNotices(t)
	ctx, cancel := contextWithCancelAfter(50 * time.Millisecond)
	defer cancel()
	in, _ := json.Marshal(shell.BashInput{Command: "sleep 10"})
	start := time.Now()
	res, err := shell.BashTool.Call(in, &tools.UseContext{Ctx: ctx}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("cancel must stop the command, took %v", time.Since(start))
	}
	if out := res.Content.(shell.BashOutput); out.ExitCode != -1 || out.MovedToBackground != "" {
		t.Errorf("canceled command = %+v", out)
	}
	if ids := shell.Jobs.IDs(); len(ids) > 0 {
		for _, id := range ids {
			if j, _ := shell.Jobs.Get(id); j.Status() == shell.JobRunning {
				t.Errorf("a canceled command must not become a background job (%s)", id)
			}
		}
	}
}

func TestLastNonEmptyLine(t *testing.T) {
	cases := map[string]string{
		"":               "",
		"a\nb\n":         "b",
		"a\nb\n\n  \n":   "b",
		"10%\r50%\r100%": "100%",
		"line\r\n":       "line",
	}
	for in, want := range cases {
		if got := shell.LastNonEmptyLine(in); got != want {
			t.Errorf("lastNonEmptyLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOutBuf_CapKeepsNewestAndReportsLoss(t *testing.T) {
	write, since := shell.NewOutBufForTest()
	write("head-")
	write(strings.Repeat("x", shell.MaxBufferBytes))
	write("-tail")
	text, end, lost := since(0)
	if !lost {
		t.Error("reading from offset 0 after the head was dropped must report loss")
	}
	if len(text) > shell.MaxBufferBytes || !strings.HasSuffix(text, "-tail") || strings.HasPrefix(text, "head") {
		t.Errorf("buffer must hold the newest output within the cap, got len %d", len(text))
	}
	if end != int64(len("head-")+shell.MaxBufferBytes+len("-tail")) {
		t.Errorf("end offset = %d", end)
	}
	if _, _, lost := since(end); lost {
		t.Error("reading from the end must not report loss")
	}
}

// Reads between writes, and the head trim, never split a UTF-8 character.
func TestOutBuf_UTF8Boundaries(t *testing.T) {
	write, since := shell.NewOutBufForTest()
	b := []byte("中文")
	write(string(b[:4])) // "中" + first byte of "文"
	text, off, _ := since(0)
	if text != "中" {
		t.Fatalf("partial rune must wait for the next read, got %q", text)
	}
	write(string(b[4:]))
	text, _, _ = since(off)
	if text != "文" {
		t.Fatalf("second read = %q, want 文", text)
	}

	write2, since2 := shell.NewOutBufForTest()
	write2("a" + strings.Repeat("中", shell.MaxBufferBytes/3+10))
	text, _, _ = since2(0)
	if !utf8.ValidString(text) {
		t.Error("trimmed buffer must start on a rune boundary")
	}
}

func TestJobs_KillAgentStopsItsJobsQuietly(t *testing.T) {
	rec := recordNotices(t)
	mine := callTool(t, shell.BashTool, shell.BashInput{Command: "sleep 30", RunInBackground: true}, &tools.UseContext{AgentID: "aworker-stop"})
	other := callTool(t, shell.BashTool, shell.BashInput{Command: "sleep 30", RunInBackground: true}, &tools.UseContext{AgentID: "aworker-keep"})
	mineID, otherID := jobIDIn(t, mine.Content.(string)), jobIDIn(t, other.Content.(string))

	shell.Jobs.KillAgent("aworker-stop")
	j, _ := shell.Jobs.Get(mineID)
	deadline := time.Now().Add(3 * time.Second)
	for j.Status() == shell.JobRunning {
		if time.Now().After(deadline) {
			t.Fatal("the stopped agent's job is still running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if o, _ := shell.Jobs.Get(otherID); o.Status() != shell.JobRunning {
		t.Error("another agent's job must keep running")
	}
	time.Sleep(100 * time.Millisecond)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.notices) != 0 {
		t.Errorf("a stopped agent must not be notified, got %+v", rec.notices)
	}
}

func TestJobs_AdoptAfterKillAllStopsAtOnce(t *testing.T) {
	recordNotices(t)
	shell.Jobs.KillAll()
	if shell.Jobs.Notifies() {
		t.Error("a closed manager must not claim to notify")
	}
	p, err := shell.Start("", "sleep 30")
	if err != nil {
		t.Fatal(err)
	}
	shell.Jobs.Adopt(p, "sleep 30", "", 0, 0)
	select {
	case <-p.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("a job adopted after shutdown must be stopped")
	}
}
