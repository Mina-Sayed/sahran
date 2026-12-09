package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func profileDir() string { return filepath.Dir(configPath()) }

func profileSocket(dir string) string {
	// Resolve aliases, including a symlinked XDG root before Sahran creates its directory.
	if root, err := filepath.EvalSymlinks(filepath.Dir(dir)); err == nil {
		dir = filepath.Join(root, filepath.Base(dir))
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	dir, _ = filepath.Abs(dir)
	return fmt.Sprintf("@sahran-%d-%x", os.Geteuid(), sha256.Sum256([]byte(dir)))
}

func checkPeer(conn *net.UnixConn) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var peer *syscall.Ucred
	var peerErr error
	if err := raw.Control(func(fd uintptr) {
		peer, peerErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return err
	}
	if peerErr != nil {
		return peerErr
	}
	if peer.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("Sahran socket belongs to another user")
	}
	return nil
}

type userListener struct{ *net.UnixListener }

func (l userListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.AcceptUnix()
		if err != nil {
			return nil, err
		}
		if checkPeer(conn) == nil {
			return conn, nil
		}
		_ = conn.Close()
	}
}

func dialProfile(ctx context.Context, _, _ string) (net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", profileSocket(profileDir()))
	if err != nil {
		return nil, err
	}
	if err := checkPeer(conn.(*net.UnixConn)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// The systemd process is consulted only for diagnostics. All commands stay on
// the socket selected by the caller's configuration directory.
func serviceProfile() string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "--user", "show", "--property=MainPID", "--value", "sahran.service").Output()
	if err != nil {
		return ""
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid <= 0 {
		return ""
	}
	proc := fmt.Sprintf("/proc/%d", pid)
	raw, err := os.ReadFile(filepath.Join(proc, "environ"))
	if err != nil {
		return ""
	}
	return profileFromEnv(strings.Split(string(raw), "\x00"))
}

func managerProfile() string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "--user", "show-environment").Output()
	if err != nil {
		return ""
	}
	return profileFromEnv(strings.Split(string(out), "\n"))
}

func profileFromEnv(envs []string) string {
	var xdg, home string
	for _, env := range envs {
		key, value, _ := strings.Cut(env, "=")
		switch key {
		case "XDG_CONFIG_HOME":
			xdg = value
		case "HOME":
			home = value
		}
	}
	if xdg == "" && home != "" {
		xdg = filepath.Join(home, ".config")
	}
	if xdg == "" {
		return ""
	}
	return filepath.Join(xdg, "sahran")
}

func profileError(selected string, port int, service string) error {
	if service != "" && profileSocket(service) != profileSocket(selected) {
		return fmt.Errorf("no daemon for %q (configured port %d). The systemd service uses %q. Match XDG_CONFIG_HOME to that service, or start sahran daemon in the selected profile",
			selected, port, service)
	}
	return fmt.Errorf("cannot connect to the Sahran daemon for %q (configured port %d). Start or restart the matching service, or run sahran daemon in this profile", selected, port)
}
