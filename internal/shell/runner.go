package shell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

const DefaultTimeout = 120 * time.Second

// Options configures a shell execution.
type Options struct {
	Command string
	Cwd     string
	Timeout time.Duration
	Mode    string // "builtin" (default) or "native"
}

// Result represents the outcome of a shell command.
type Result struct {
	Output   string
	ExitCode int
	TimedOut bool
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Run executes opts.Command using either the pure-Go bash interpreter ("builtin")
// or the OS native shell ("native").
func Run(ctx context.Context, opts Options) (Result, error) {
	cwd := opts.Cwd
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return Result{}, err
		}
	}
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		return Result{}, err
	}
	info, err := os.Stat(absCwd)
	if err != nil || !info.IsDir() {
		return Result{}, fmt.Errorf("working directory does not exist: %s", absCwd)
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	mode := strings.ToLower(strings.TrimSpace(opts.Mode))
	if mode == "" || mode == "builtin" {
		return runBuiltin(ctx, opts.Command, absCwd, timeout)
	}
	if mode == "native" {
		return runNative(ctx, opts.Command, absCwd, timeout)
	}
	return Result{}, fmt.Errorf("unknown shell mode: %q (expected builtin or native)", opts.Mode)
}

func runBuiltin(parentCtx context.Context, command, absCwd string, timeout time.Duration) (Result, error) {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		return Result{
			Output:   err.Error(),
			ExitCode: 2,
		}, nil
	}

	out := &syncBuffer{}
	runner, err := interp.New(
		interp.Dir(absCwd),
		interp.Env(expand.ListEnviron(os.Environ()...)),
		interp.StdIO(nil, out, out),
		interp.ExecHandler(interp.DefaultExecHandler(2*time.Second)),
	)
	if err != nil {
		return Result{}, err
	}

	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	runErr := runner.Run(ctx, file)
	res := Result{
		Output:   out.String(),
		ExitCode: 0,
	}

	if runErr == nil {
		return res, nil
	}

	var exitStatus interp.ExitStatus
	if errors.As(runErr, &exitStatus) {
		res.ExitCode = int(exitStatus)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			res.TimedOut = true
		}
		return res, nil
	}

	if errors.Is(runErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
		res.ExitCode = 124
		return res, nil
	}

	if errors.Is(runErr, context.Canceled) {
		return res, runErr
	}

	if res.Output != "" && !strings.HasSuffix(res.Output, "\n") {
		res.Output += "\n"
	}
	res.Output += runErr.Error()
	res.ExitCode = 1
	return res, nil
}
