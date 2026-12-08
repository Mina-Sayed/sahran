package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeInhibit(t *testing.T, script string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "systemd-inhibit")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(path)+":"+os.Getenv("PATH"))
}

const passThroughInhibit = `
while [ "$#" -gt 0 ]; do
	case "$1" in
		--*) shift ;;
		*) exec "$@" ;;
	esac
done
exit 1
`

func TestInhibitorAllowsRepeatedDeliberateRestarts(t *testing.T) {
	fakeInhibit(t, passThroughInhibit)
	e := testEngine(t)
	t.Cleanup(e.shutdown)
	for turn := 0; turn < 6; turn++ {
		e.acquireInhibit()
		if e.inh == nil {
			t.Fatalf("did not acquire a lock on deliberate restart %d", turn+1)
		}
		in := e.inh
		e.releaseInhibit()
		if in.alive() {
			t.Fatalf("helper remained alive after release %d", turn+1)
		}
	}
}

func TestInhibitorDoesNotReportAHelperThatFailsBeforeLocking(t *testing.T) {
	fakeInhibit(t, "exit 1")
	e := testEngine(t)
	t.Cleanup(e.shutdown)
	for i := 0; i < 3; i++ {
		e.acquireInhibit()
		if e.inh != nil {
			t.Fatal("reported a sleep lock before the command confirmed it")
		}
	}
	if !e.inhBackoff.After(time.Now()) {
		t.Fatal("repeated startup failures should back off")
	}
	if len(e.Snapshot().Events) == 0 {
		t.Fatal("lock failure was not reported")
	}
}

func TestInhibitorReacquiresAfterAnUnexpectedExit(t *testing.T) {
	fakeInhibit(t, passThroughInhibit)
	e := testEngine(t)
	t.Cleanup(e.shutdown)
	e.acquireInhibit()
	first := e.inh
	if first == nil {
		t.Fatal("initial lock not acquired")
	}
	_ = first.input.Close()
	select {
	case <-first.done:
	case <-time.After(2 * time.Second):
		t.Fatal("helper did not release its lock after the daemon's pipe closed")
	}
	e.acquireInhibit()
	if e.inh == first || !e.sleepingBlocked() || len(e.inhFailures) != 1 {
		t.Fatal("unexpected exit did not result in one failure and a new lock")
	}
}

func TestDescribeWhenSleepProtectionFails(t *testing.T) {
	cfg := defaultConfig()
	cfg.Mode = "on"
	state, headline, _ := describe(cfg, false, false, false, false, nil, 40, 80)
	if state != "watching" || !strings.Contains(headline, "unavailable") {
		t.Fatalf("unexpected headline for a missing lock: %q", headline)
	}
}
