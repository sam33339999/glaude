package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/tunsuy/glaude/internal/sessionview"
)

// newViewCmd creates `glaude view`: a local, read-only web page for browsing
// this project's sessions and the logs of the agents they delegated to.
func newViewCmd() *cobra.Command {
	var (
		port   int
		noOpen bool
	)
	cmd := &cobra.Command{
		Use:   "view",
		Short: "Browse this project's sessions and agent logs in a local web page",
		Long: longDesc(`
			Starts a read-only web server on 127.0.0.1 that shows the sessions
			recorded for the current directory: each conversation, its tool
			calls and results, and what every delegated agent did.

			Nothing is modified and nothing leaves this machine. Reload the page
			to see a session that is still running. Press Ctrl+C to stop.`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cwd, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("view: working dir: %w", err)
			}
			ln, err := listenLocal(port)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return runView(ctx, cwd, ln, viewOpener(noOpen), cmd.OutOrStdout())
		},
	}
	cmd.Flags().IntVar(&port, "port", 0, "Port to listen on (default: any free port)")
	cmd.Flags().BoolVar(&noOpen, "no-open", false, "Print the URL without opening a browser")
	return cmd
}

// viewOpener returns what opens the page: the default browser, or nothing
// under --no-open.
func viewOpener(noOpen bool) func(string) error {
	if noOpen {
		return nil
	}
	return openBrowser
}

// listenLocal listens on the loopback interface only; port 0 picks a free
// port.
func listenLocal(port int) (net.Listener, error) {
	addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("view: listen on %s: %w", addr, err)
	}
	return ln, nil
}

// runView serves the view of the project at cwd on ln until ctx ends. It
// prints the URL to out and passes it to open (nil: do not open a browser);
// a browser that fails to open is reported, not fatal — the URL is printed.
func runView(ctx context.Context, cwd string, ln net.Listener, open func(string) error, out io.Writer) error {
	srv := &http.Server{
		Handler:           sessionview.NewHandler(cwd),
		ReadHeaderTimeout: 5 * time.Second,
	}
	url := "http://" + ln.Addr().String() + "/"
	fmt.Fprintf(out, "glaude view: %s  (Ctrl+C to stop)\n", url)

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	if open != nil {
		if err := open(url); err != nil {
			fmt.Fprintf(out, "Could not open a browser (%v); open the URL above yourself.\n", err)
		}
	}

	select {
	case err := <-served:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("view: serve: %w", err)
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
	}
	return nil
}
