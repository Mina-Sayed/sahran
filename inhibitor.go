package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const (
	inhibitorStartupTimeout = 2 * time.Second
	inhibitorStopTimeout    = 500 * time.Millisecond
	inhibitorFailureWindow  = 30 * time.Second
	inhibitorRetryDelay     = time.Minute
	inhibitorFailureLimit   = 3
)

type inhibitor struct {
	cmd   *exec.Cmd
	input io.WriteCloser
	done  chan struct{}
	err   error // available after done closes
}

func startInhibitor() (*inhibitor, error) {
	// systemd-inhibit runs the command only after acquiring the lock. The
	// command acknowledges that and waits for EOF, which also releases the
	// lock if the daemon exits unexpectedly.
	cmd := exec.Command("systemd-inhibit", "--what=handle-lid-switch:sleep", "--who=sahran",
		"--why=AI agents are running", "--mode=block", "/bin/sh", "-c", "printf R; IFS= read -r _ || :")
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	ready, output, err := os.Pipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	defer ready.Close()
	if err := ready.SetReadDeadline(time.Now().Add(inhibitorStartupTimeout)); err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, err
	}
	cmd.Stdout = output
	err = cmd.Start()
	_ = output.Close()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	in := &inhibitor{cmd: cmd, input: input, done: make(chan struct{})}
	go func() {
		in.err = cmd.Wait()
		close(in.done)
	}()

	var signal [1]byte
	_, err = io.ReadFull(ready, signal[:])
	if err != nil || signal[0] != 'R' || !in.alive() {
		in.stop()
		if err == nil {
			err = fmt.Errorf("helper exited or sent an invalid acknowledgment")
		}
		return nil, fmt.Errorf("no sleep lock acknowledgment: %w", err)
	}
	return in, nil
}

func (in *inhibitor) alive() bool {
	select {
	case <-in.done:
		return false
	default:
		return true
	}
}

func (in *inhibitor) stop() {
	_ = in.input.Close()
	select {
	case <-in.done:
		return
	case <-time.After(inhibitorStopTimeout):
	}
	// A stalled helper must be stopped even if it never started its command.
	if in.alive() {
		_ = syscall.Kill(-in.cmd.Process.Pid, syscall.SIGKILL)
	}
	select {
	case <-in.done:
	case <-time.After(inhibitorStopTimeout):
	}
}

func (e *Engine) sleepingBlocked() bool {
	return e.inh != nil && e.inh.alive()
}

func (e *Engine) acquireInhibit() {
	if e.sleepingBlocked() {
		return
	}
	if e.inh != nil {
		message := "Sleep lock helper exited unexpectedly."
		if e.inh.err != nil {
			message = fmt.Sprintf("Sleep lock helper exited unexpectedly: %v.", e.inh.err)
		}
		e.inhibitorFailed(message)
		e.inh = nil
	}
	if time.Now().Before(e.inhBackoff) {
		return
	}
	in, err := startInhibitor()
	if err != nil {
		e.inhibitorFailed("Could not block sleep: " + err.Error())
		return
	}
	e.inh = in
	go func() {
		<-in.done
		e.kickNow()
	}()
	e.log("info", "Sleep is now blocked.")
}

func (e *Engine) inhibitorFailed(message string) {
	now := time.Now()
	recent := e.inhFailures[:0]
	for _, at := range e.inhFailures {
		if now.Sub(at) < inhibitorFailureWindow {
			recent = append(recent, at)
		}
	}
	e.inhFailures = append(recent, now)
	if len(e.inhFailures) >= inhibitorFailureLimit {
		e.inhFailures = nil
		e.inhBackoff = now.Add(inhibitorRetryDelay)
		message += " Retrying in a minute after repeated failures."
	}
	e.log("warn", message)
}

func (e *Engine) releaseInhibit() {
	if e.inh == nil {
		return
	}
	e.inh.stop()
	e.inh = nil
	e.log("info", "Sleep is allowed again.")
}
