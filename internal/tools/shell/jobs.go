package shell

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// JobStatus is the lifecycle state of a background shell job.
type JobStatus string

const (
	JobRunning   JobStatus = "running"
	JobCompleted JobStatus = "completed" // exited with code 0
	JobFailed    JobStatus = "failed"    // exited non-zero
	JobKilled    JobStatus = "killed"    // stopped by KillShell or shutdown
)

// JobNotice reports that a background job finished. AgentID names the agent
// that started it ("" = main session) so the notice can wake that agent.
type JobNotice struct {
	ID         string
	Command    string
	AgentID    string
	Status     JobStatus
	ExitCode   int
	Elapsed    time.Duration
	OutputTail string
}

// Job is one command running (or finished) in the background.
type Job struct {
	ID      string
	Command string
	AgentID string
	proc    *Process

	mu        sync.Mutex
	outOffset int64 // BashOutput read positions
	errOffset int64
	// quiet suppresses the completion notice: set when the job is stopped on
	// purpose (KillShell, its agent stopped, shutdown), since telling the
	// model "the job you killed was killed" would only start another turn.
	quiet bool
}

// Status reports the job's current lifecycle state.
func (j *Job) Status() JobStatus {
	if !j.proc.Exited() {
		return JobRunning
	}
	switch {
	case j.proc.Killed():
		return JobKilled
	case j.proc.ExitCode() == 0:
		return JobCompleted
	default:
		return JobFailed
	}
}

// JobRead is the output a job produced since the previous read.
type JobRead struct {
	Status   JobStatus
	ExitCode int
	Elapsed  time.Duration
	Stdout   string
	Stderr   string
	// Lost is true when part of the unread output was dropped by the buffer cap.
	Lost bool
}

// ReadNew returns the output produced since the previous ReadNew and advances
// the read position.
func (j *Job) ReadNew() JobRead {
	j.mu.Lock()
	defer j.mu.Unlock()
	// Read the status first: output written before exit is then fully visible.
	st := j.Status()
	out, outEnd, lostOut := j.proc.stdout.since(j.outOffset)
	errText, errEnd, lostErr := j.proc.stderr.since(j.errOffset)
	j.outOffset, j.errOffset = outEnd, errEnd
	r := JobRead{Status: st, Elapsed: j.proc.Elapsed(), Stdout: out, Stderr: errText, Lost: lostOut || lostErr}
	if st != JobRunning {
		r.ExitCode = j.proc.ExitCode()
	}
	return r
}

// JobManager tracks background shell jobs for the whole process.
type JobManager struct {
	mu     sync.Mutex
	jobs   map[string]*Job
	seq    int
	notify func(JobNotice)
	closed bool // KillAll ran: adopt nothing more, notify nobody
	// leftovers are finished foreground commands whose children still run.
	leftovers []leftover
}

// leftover is a finished command that left processes running in its group.
type leftover struct {
	proc    *Process
	agentID string
}

// NewJobManager returns an empty manager.
func NewJobManager() *JobManager {
	return &JobManager{jobs: make(map[string]*Job)}
}

// Jobs is the process-wide manager shared by the Bash, BashOutput and
// KillShell tools (tools are singletons, so their state is too).
var Jobs = NewJobManager()

// SetNotifier sets the function told when a job finishes (nil = nobody) and
// reopens a manager closed by KillAll. It runs on the job's own goroutine.
// Interactive sessions set it; headless runs leave it nil because nothing
// drains the notices there.
func (m *JobManager) SetNotifier(fn func(JobNotice)) {
	m.mu.Lock()
	m.notify = fn
	m.closed = false
	m.mu.Unlock()
}

// Notifies reports whether a finished job will be announced to the model.
// Without a notifier, the Bash tool keeps the old kill-on-timeout behavior
// rather than moving a command somewhere nobody will hear from it.
func (m *JobManager) Notifies() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.notify != nil && !m.closed
}

// Adopt registers a started process as a background job and watches it until
// it exits, then sends a JobNotice. Output already shown to the model (the
// first outOff/errOff bytes of each stream) is skipped by BashOutput.
func (m *JobManager) Adopt(p *Process, command, agentID string, outOff, errOff int64) *Job {
	m.mu.Lock()
	m.seq++
	j := &Job{ID: fmt.Sprintf("bash_%d", m.seq), Command: command, AgentID: agentID, proc: p, outOffset: outOff, errOffset: errOff}
	m.jobs[j.ID] = j
	closed := m.closed
	m.mu.Unlock()
	if closed {
		// Adopted after shutdown began: nothing will be left to stop it.
		j.stopQuietly()
	}

	go func() {
		<-p.Done()
		m.mu.Lock()
		notify := m.notify
		if m.closed {
			notify = nil
		}
		m.mu.Unlock()
		j.mu.Lock()
		quiet := j.quiet
		j.mu.Unlock()
		if notify == nil || quiet {
			return
		}
		notify(JobNotice{
			ID:         j.ID,
			Command:    command,
			AgentID:    agentID,
			Status:     j.Status(),
			ExitCode:   p.ExitCode(),
			Elapsed:    p.Elapsed(),
			OutputTail: outputTail(p.Stdout()+p.Stderr(), noticeTailLines),
		})
	}()
	return j
}

// TrackLeftover remembers a finished foreground command whose children are
// still running (`npm run dev &`), so they are stopped with the session (or
// with the agent that started them) like background jobs. They run in their
// own session, and nothing else would ever stop them. It does nothing when
// the command left no process behind.
func (m *JobManager) TrackLeftover(p *Process, agentID string) {
	if !p.leftoverAlive() {
		return
	}
	m.mu.Lock()
	kept := m.leftovers[:0]
	for _, l := range m.leftovers {
		if l.proc.leftoverAlive() {
			kept = append(kept, l)
		}
	}
	for i := len(kept); i < len(m.leftovers); i++ {
		m.leftovers[i] = leftover{}
	}
	closed := m.closed
	if !closed {
		kept = append(kept, leftover{proc: p, agentID: agentID})
	}
	m.leftovers = kept
	m.mu.Unlock()
	if closed {
		// Finished after shutdown began: nothing will be left to stop it.
		p.Kill()
	}
}

// takeLeftovers removes and returns the leftovers of one agent, or all of
// them when all is true.
func (m *JobManager) takeLeftovers(agentID string, all bool) []*Process {
	m.mu.Lock()
	defer m.mu.Unlock()
	var taken []*Process
	kept := m.leftovers[:0]
	for _, l := range m.leftovers {
		if all || l.agentID == agentID {
			taken = append(taken, l.proc)
		} else {
			kept = append(kept, l)
		}
	}
	for i := len(kept); i < len(m.leftovers); i++ {
		m.leftovers[i] = leftover{}
	}
	m.leftovers = kept
	return taken
}

// Get returns a job by ID.
func (m *JobManager) Get(id string) (*Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[strings.TrimSpace(id)]
	return j, ok
}

// IDs lists every known job ID in start order.
func (m *JobManager) IDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0, len(m.jobs))
	for id := range m.jobs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(a, b int) bool { return jobSeq(ids[a]) < jobSeq(ids[b]) })
	return ids
}

func jobSeq(id string) int {
	var n int
	_, _ = fmt.Sscanf(id, "bash_%d", &n)
	return n
}

// stopQuietly kills the job (and children it left behind) without a notice.
func (j *Job) stopQuietly() {
	j.mu.Lock()
	j.quiet = true
	j.mu.Unlock()
	j.proc.Kill()
}

// Kill stops a job on request; no completion notice is sent for it. It
// reports false when the ID is unknown.
func (m *JobManager) Kill(id string) (*Job, bool) {
	j, ok := m.Get(id)
	if !ok {
		return nil, false
	}
	j.stopQuietly()
	<-j.proc.Done()
	return j, true
}

// KillAgent stops every job an agent started (its agent was stopped: a
// finished job must not wake it again, and its processes must not linger).
func (m *JobManager) KillAgent(agentID string) {
	if agentID == "" {
		return
	}
	for _, j := range m.snapshot() {
		if j.AgentID == agentID {
			j.stopQuietly()
		}
	}
	for _, p := range m.takeLeftovers(agentID, false) {
		p.Kill()
	}
}

func (m *JobManager) snapshot() []*Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	jobs := make([]*Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		jobs = append(jobs, j)
	}
	return jobs
}

// KillAll stops every job, including children finished commands left
// running, foreground ones too (called on shutdown so no command outlives the session; they run
// in their own sessions and would survive it). Notices are suppressed, and a
// job adopted afterwards is stopped at once.
func (m *JobManager) KillAll() {
	m.mu.Lock()
	m.notify = nil
	m.closed = true
	m.mu.Unlock()
	jobs := m.snapshot()
	for _, j := range jobs {
		j.stopQuietly()
	}
	for _, p := range m.takeLeftovers("", true) {
		p.Kill()
	}
	for _, j := range jobs {
		<-j.proc.Done()
	}
}

// noticeTailLines is how many output lines a completion notice carries.
const noticeTailLines = 20

// outputTail returns the last n lines of s.
func outputTail(s string, n int) string {
	s = strings.TrimRight(s, "\n")
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// FormatJobNotice renders the message injected into the conversation of the
// agent that started the job.
func FormatJobNotice(n JobNotice) string {
	var sb strings.Builder
	sb.WriteString("<bash-notification>\n")
	fmt.Fprintf(&sb, "<shell-id>%s</shell-id>\n", n.ID)
	fmt.Fprintf(&sb, "<command>%s</command>\n", n.Command)
	fmt.Fprintf(&sb, "<status>%s</status>\n", n.Status)
	if n.Status != JobKilled {
		fmt.Fprintf(&sb, "<exit-code>%d</exit-code>\n", n.ExitCode)
	}
	fmt.Fprintf(&sb, "<elapsed>%s</elapsed>\n", FormatElapsed(n.Elapsed))
	if n.OutputTail != "" {
		fmt.Fprintf(&sb, "<output-tail>\n%s\n</output-tail>\n", n.OutputTail)
	}
	sb.WriteString("</bash-notification>\n")
	fmt.Fprintf(&sb, "Background command %s finished. Use BashOutput with bash_id %q to read its full output.", n.ID, n.ID)
	return sb.String()
}

// FormatElapsed renders a duration as "45s" or "3m12s".
func FormatElapsed(d time.Duration) string {
	secs := int(d.Seconds())
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	if secs < 3600 {
		return fmt.Sprintf("%dm%02ds", secs/60, secs%60)
	}
	return fmt.Sprintf("%dh%02dm", secs/3600, (secs%3600)/60)
}
