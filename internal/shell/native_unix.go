//go:build !windows

package shell

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"
)

func findUnixShell() string {
	if p, err := exec.LookPath("bash"); err == nil {
		return p
	}
	if p, err := exec.LookPath("sh"); err == nil {
		return p
	}
	return "/bin/sh"
}

func runNative(parentCtx context.Context, command, absCwd string, timeout time.Duration) (Result, error) {
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	shellPath := findUnixShell()
	cmd := exec.Command(shellPath, "-c", command)
	cmd.Dir = absCwd
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	out := &syncBuffer{}
	cmd.Stdout = out
	cmd.Stderr = out

	if err := cmd.Start(); err != nil {
		return Result{}, err
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	var waitErr error
	timedOut := false
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		timedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		waitErr = <-done
	}

	res := Result{
		Output:   out.String(),
		TimedOut: timedOut,
	}

	if timedOut {
		res.ExitCode = 124
		return res, nil
	}
	if errors.Is(ctx.Err(), context.Canceled) && waitErr != nil {
		return res, ctx.Err()
	}
	if waitErr == nil {
		return res, nil
	}
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		return res, nil
	}
	return res, waitErr
}
