package bootstrap

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/tunsuy/glaude/internal/coordinator"
	"github.com/tunsuy/glaude/internal/msgqueue"
	"github.com/tunsuy/glaude/internal/tools"
	"github.com/tunsuy/glaude/internal/tools/shell"
)

// bashJobNotifier routes the notice of a finished background Bash job to the
// conversation that started it, so the model is woken instead of polling:
//
//   - a sub-agent's job goes to that agent through the coordinator (a running
//     agent gets it at its next turn boundary; a finished one is reopened
//     with its context, since it was told it would be notified);
//   - the main session's job — or a sub-agent's that cannot be reached — is
//     queued as an external prompt, which the TUI drains between turns (or at
//     once when idle).
func bashJobNotifier(mq *msgqueue.MessageQueue, coord tools.AgentCoordinator, logf func(string, ...any)) func(shell.JobNotice) {
	return func(n shell.JobNotice) {
		text := shell.FormatJobNotice(n)
		if n.AgentID != "" && coord != nil {
			// A stopped agent stays stopped (SendMessage would reopen it);
			// its jobs are normally killed with it, this covers the race.
			if st, err := coord.GetAgentStatus(context.Background(), n.AgentID); err == nil && st == string(coordinator.AgentStatusStopped) {
				return
			}
			err := coord.SendMessage(context.Background(), n.AgentID, text)
			if err == nil {
				return
			}
			if logf != nil {
				logf("bootstrap: bash job %s: notify agent %s: %v", n.ID, n.AgentID, err)
			}
			text = fmt.Sprintf("(This background command was started by agent %s, which could not be notified: %v)\n%s", n.AgentID, err, text)
		}
		if mq != nil {
			mq.Enqueue(msgqueue.NewCommand(text, msgqueue.ModeExternalPrompt, msgqueue.PriorityLater))
		}
	}
}

// killJobsOnSignal stops background Bash jobs when one of sigs arrives.
// Such a signal ends glaude without running deferred cleanup, and the jobs
// run in their own sessions, so it would not reach them: they would keep
// running (a dev server holding its port) after glaude is gone. After
// stopping them the default action is restored and the signal re-raised.
//
// The interactive session passes SIGHUP (the terminal hung up; Bubble Tea
// turns SIGTERM into a normal return). A headless run also passes SIGTERM.
func killJobsOnSignal(sigs ...os.Signal) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, sigs...)
	go func() {
		sig := <-ch
		shell.Jobs.KillAll()
		signal.Reset(sigs...)
		if p, err := os.FindProcess(os.Getpid()); err == nil {
			_ = p.Signal(sig)
		}
	}()
}
