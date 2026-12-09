package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

type pauseJournal struct {
	BootID string         `json:"boot_id"`
	PIDs   map[int]uint64 `json:"pids"`
}

func journalPath() string {
	return filepath.Join(filepath.Dir(configPath()), "paused-processes.json")
}

func lockDaemon() (*os.File, error) {
	dir := filepath.Dir(configPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "daemon.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("daemon or recovery already running: %w", err)
	}
	return f, nil
}

func writePaused(pids map[int]uint64) error {
	path := journalPath()
	if len(pids) == 0 {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	boot := readTrim("/proc/sys/kernel/random/boot_id")
	if boot == "" {
		return fmt.Errorf("boot identity unavailable")
	}
	data, err := json.Marshal(pauseJournal{BootID: boot, PIDs: pids})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".paused-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// pidfd identifies the kernel process object, avoiding PID-reuse races between
// reading /proc and signalling. Fail closed on unsupported kernels/architectures.
func signalProcess(pid int, start uint64, sig syscall.Signal) error {
	if pid <= 1 || start == 0 || pid == os.Getpid() {
		return syscall.ESRCH
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return syscall.ENOSYS
	}
	const pidfdOpen = 434
	const pidfdSendSignal = 424
	fd, _, errno := syscall.Syscall(pidfdOpen, uintptr(pid), 0, 0)
	if errno != 0 {
		return errno
	}
	defer syscall.Close(int(fd))
	fi, err := os.Stat(fmt.Sprintf("/proc/%d", pid))
	if err != nil {
		return syscall.ESRCH
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Getuid() || !sameProcess(pid, start) {
		return syscall.ESRCH
	}
	_, _, errno = syscall.Syscall6(pidfdSendSignal, fd, uintptr(sig), 0, 0, 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

func restorePaused(pids map[int]uint64) (int, error) {
	n := 0
	for pid, start := range pids {
		err := signalProcess(pid, start, syscall.SIGCONT)
		if err == nil {
			n++
		} else if !errors.Is(err, syscall.ESRCH) {
			continue // retain the entry for the next recovery attempt
		}
		delete(pids, pid)
	}
	if err := writePaused(pids); err != nil {
		return n, err
	}
	if len(pids) > 0 {
		return n, fmt.Errorf("%d paused processes still need recovery", len(pids))
	}
	return n, nil
}

func recoverPaused() (int, error) {
	data, err := os.ReadFile(journalPath())
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var journal pauseJournal
	if err := json.Unmarshal(data, &journal); err != nil {
		return 0, err
	}
	boot := readTrim("/proc/sys/kernel/random/boot_id")
	if boot == "" {
		return 0, fmt.Errorf("boot identity unavailable")
	}
	if journal.BootID != boot {
		return 0, writePaused(nil)
	}
	return restorePaused(journal.PIDs)
}
