//go:build windows

package shell

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"time"
)

func findWindowsShell() (string, []string) {
	if p, err := exec.LookPath("pwsh.exe"); err == nil {
		return p, []string{"-NoProfile", "-NonInteractive", "-Command"}
	}
	if p, err := exec.LookPath("powershell.exe"); err == nil {
		return p, []string{"-NoProfile", "-NonInteractive", "-Command"}
	}
	if p, err := exec.LookPath("cmd.exe"); err == nil {
		return p, []string{"/C"}
	}
	return "cmd.exe", []string{"/C"}
}

func runNative(parentCtx context.Context, command, absCwd string, timeout time.Duration) (Result, error) {
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	shellPath, baseArgs := findWindowsShell()
	args := append(baseArgs, command)
	cmd := exec.Command(shellPath, args...)
	cmd.Dir = absCwd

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
			_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
			_ = cmd.Process.Kill()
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
