// Command chainwatch-app is the desktop window.
//
// Double-click it: a window opens, you paste a wallet address, and you get
// the same report the terminal command prints. It serves its own interface
// from loopback and hosts it in a Chromium app window, so there is one file
// to copy and nothing to install.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Persik17/chainwatch/internal/ui"
)

// version is stamped in at build time with -ldflags.
var version = "dev"

const (
	// idleLimit is how long the server waits after the heartbeat stops
	// before shutting down. Closing the window stops the pings, and this is
	// the delay before the process notices. Long enough to survive a reload
	// or a sleeping laptop tab, short enough not to linger.
	idleLimit = 20 * time.Second

	idleCheck = 2 * time.Second
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("chainwatch-app", flag.ContinueOnError)
	fs.SetOutput(stderr)

	port := fs.Int("port", 0, "port to listen on, 0 picks a free one")
	noWindow := fs.Bool("no-window", false, "only serve, do not open a window")
	keepAlive := fs.Bool("keep-alive", false, "do not exit when the window closes")

	fs.Usage = func() {
		fmt.Fprintf(stderr, "chainwatch-app %s\n\n", version)
		fmt.Fprintln(stderr, "  Opens a window for looking at where a wallet sent money.")
		fmt.Fprintln(stderr, "\nFlags:")
		fs.PrintDefaults()
		fmt.Fprintln(stderr, "\nNo API key is needed. Every source is a public endpoint.")
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}

	// Loopback only. Nothing off this machine can reach it, which matters
	// because the server will happily answer any question it is asked.
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		fmt.Fprintln(stderr, "error: cannot listen:", err)
		return 1
	}

	url := fmt.Sprintf("http://127.0.0.1:%d/", ln.Addr().(*net.TCPAddr).Port)
	server := ui.NewServer(version, os.Getenv("TRON_PRO_API_KEY"))

	httpSrv := &http.Server{
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.Serve(ln) }()

	fmt.Fprintln(stdout, "chainwatch", version)
	fmt.Fprintln(stdout, "serving", url)

	if !*noWindow {
		if err := ui.Open(url); err != nil {
			// No Chromium is not fatal: the default browser still shows the
			// same interface, it just looks like a tab.
			fmt.Fprintln(stderr, "note:", err, "- falling back to the default browser")
			if err := ui.OpenDefault(url); err != nil {
				fmt.Fprintln(stderr, "error: could not open a window:", err)
				fmt.Fprintln(stderr, "open this address yourself:", url)
			}
		}
	}

	reason := wait(ctx, errCh, server, *noWindow || *keepAlive)
	fmt.Fprintln(stdout, "shutting down:", reason)

	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)

	return 0
}

// wait blocks until something says it is time to stop, and reports which.
func wait(ctx context.Context, errCh <-chan error, server *ui.Server, ignoreIdle bool) string {
	ticker := time.NewTicker(idleCheck)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return "interrupted"

		case err := <-errCh:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				return "server error: " + err.Error()
			}
			return "server stopped"

		case <-ticker.C:
			if ignoreIdle {
				continue
			}
			// The window is the only client. When it stops saying it is
			// there, there is nobody left to serve.
			if server.Idle() > idleLimit {
				return "window closed"
			}
		}
	}
}
