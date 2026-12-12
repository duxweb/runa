//go:build unix

package runtime

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/duxweb/runa/command"
	"github.com/duxweb/runa/host"
)

func TestServeProcessSignals(t *testing.T) {
	// Use the test binary as a separate process so signal registration and
	// termination cannot affect the test runner or concurrent applications.
	if len(os.Args) == 4 && os.Args[2] == "--" {
		runSignalChild(t, os.Args[3])
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode     string
		signal   syscall.Signal
		graceful bool
	}{
		{"default", syscall.SIGTERM, true},
		{"serve", syscall.SIGINT, true},
		{"execute", syscall.SIGTERM, false},
		{"other", syscall.SIGTERM, false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestServeProcessSignals$", "--", tc.mode)
			cmd.Dir = t.TempDir()
			cmd.Stderr = os.Stderr
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cancel()
					_ = cmd.Wait()
				}
			}()
			reader := bufio.NewReader(stdout)
			addr, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("child startup: %q, %v", addr, err)
			}
			var response *http.Response
			if tc.graceful {
				// The handler flushes its headers, then blocks until HTTP
				// shutdown starts. An early process exit truncates the body.
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+strings.TrimSpace(addr)+"/", nil)
				if err != nil {
					t.Fatal(err)
				}
				response, err = http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
			}
			if err := cmd.Process.Signal(tc.signal); err != nil {
				t.Fatal(err)
			}
			if response != nil {
				body, err := io.ReadAll(response.Body)
				if err != nil || string(body) != "completed" {
					t.Fatalf("response: %q, %v", body, err)
				}
			}
			output, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			err = cmd.Wait()
			if tc.graceful {
				if err != nil {
					t.Fatalf("child exit: %v\n%s", err, output)
				}
			} else if status := cmd.ProcessState.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != tc.signal {
				t.Fatalf("caller should own signal handling: %v\n%s", err, output)
			}
		})
	}
}

type signalHost struct {
	*host.HTTPServer
	startContext context.Context
	calls        *[]string
}

func (h *signalHost) Start(ctx context.Context) error {
	h.startContext = ctx
	if err := h.HTTPServer.Start(ctx); err != nil {
		return err
	}
	fmt.Println(h.Addr())
	return nil
}

func (h *signalHost) Stop(ctx context.Context) error {
	*h.calls = append(*h.calls, "host:stop")
	if h.startContext.Err() != nil || ctx.Err() != nil {
		return errors.New("signal canceled a host context")
	}
	return h.HTTPServer.Stop(ctx)
}

type signalCommand struct{}

func (signalCommand) Name() string    { return "other" }
func (signalCommand) Summary() string { return "Wait for the caller" }
func (signalCommand) Run(ctx context.Context, _ *command.Context) error {
	fmt.Println("ready")
	<-ctx.Done()
	return ctx.Err()
}

func runSignalChild(t *testing.T, mode string) {
	os.Args = os.Args[:1:1]
	if mode == "serve" || mode == "other" {
		os.Args = append(os.Args, mode)
	}
	var calls []string
	h := &signalHost{calls: &calls}
	h.HTTPServer = host.NewHTTP(host.HTTPConfig{
		Addr: "127.0.0.1:0",
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.(http.Flusher).Flush()
			for h.Status() != host.Stopping {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(time.Millisecond):
				}
			}
			_, _ = io.WriteString(w, "completed")
		}),
	})
	app := New(Writer(io.Discard)).Host(h).Command(signalCommand{}).
		Service(lifecycleRecorder{name: "service", calls: &calls}).
		Module(lifecycleRecorder{name: "module", calls: &calls})
	if mode == "execute" {
		t.Fatalf("Execute returned: %v", app.Execute(context.Background(), nil))
	}
	if err := app.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.Status() != host.Stopped || !slices.Equal(calls, []string{
		"service:init", "module:init", "service:register", "module:register", "service:boot", "module:boot",
		"host:stop", "module:shutdown", "service:shutdown",
	}) {
		t.Fatalf("unexpected lifecycle: %v", calls)
	}
}
