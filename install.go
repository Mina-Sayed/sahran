package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func homeDir() string { h, _ := os.UserHomeDir(); return h }

func installBinPath() string { return filepath.Join(homeDir(), ".local", "bin", "sahran") }

func unitPath() string {
	return filepath.Join(homeDir(), ".config", "systemd", "user", "sahran.service")
}

func unitText(bin string) string {
	bin = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "%", "%%", "$", "$$").Replace(bin)
	return fmt.Sprintf(`[Unit]
Description=sahran - keep AI agents running with the lid closed

[Service]
Type=simple
ExecStart="%[1]s" daemon
ExecStopPost="%[1]s" resume
Restart=on-failure
RestartSec=3

[Install]
WantedBy=default.target
`, bin)
}

func copySelf(dest string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe == dest {
		return nil
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".sahran-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest) // rename works even if the old binary is running
}

func sysctl(args ...string) error {
	c := exec.Command("systemctl", append([]string{"--user"}, args...)...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return c.Run()
}

func runInstall() error {
	if os.Geteuid() == 0 {
		return fmt.Errorf("install sahran as your normal user, not root")
	}
	service := serviceProfile()
	if service != "" && profileSocket(service) != profileSocket(profileDir()) {
		return profileError(profileDir(), loadConfig().Port, service)
	}
	if service == "" {
		if manager := managerProfile(); manager != "" && profileSocket(manager) != profileSocket(profileDir()) {
			return fmt.Errorf("installer profile %q differs from the systemd user environment %q. Match XDG_CONFIG_HOME before installing", profileDir(), manager)
		}
	}
	bin := installBinPath()
	if err := copySelf(bin); err != nil {
		return fmt.Errorf("copying binary: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(unitPath()), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(unitPath(), []byte(unitText(bin)), 0o644); err != nil {
		return err
	}
	if _, err := os.Stat(configPath()); os.IsNotExist(err) {
		if err := defaultConfig().save(); err != nil {
			return err
		}
	}
	if err := sysctl("daemon-reload"); err != nil {
		return err
	}
	if err := sysctl("enable", "sahran.service"); err != nil {
		return err
	}
	if err := sysctl("restart", "sahran.service"); err != nil { // also applies upgrades
		return err
	}
	fmt.Print(`
sahran is installed and running.

  Open the dashboard   sahran ui
  Terminal view        sahran tui
  Logs                 journalctl --user -u sahran -f

` + desktopInstructions(commandAvailable("omarchy"), commandAvailable("waybar")))
	return nil
}

func commandAvailable(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func desktopInstructions(omarchy, waybar bool) string {
	if omarchy {
		return `On Omarchy, install the native bar plugin and add Sahran in the bar settings:

  omarchy plugin add https://github.com/Mina-Sayed/sahran.git --enable

Left click opens the dashboard. Right click toggles Auto/Off.
`
	}
	if !waybar {
		return ""
	}
	return `Add it to Waybar (~/.config/waybar/config.jsonc):

  "custom/sahran": {
    "exec": "sahran waybar",
    "return-type": "json",
    "interval": 3,
    "on-click": "sahran toggle",
    "on-click-right": "sahran ui"
  }

...then put "custom/sahran" in modules-right and style it in style.css:

  #custom-sahran.awake    { color: #f6b73c; }
  #custom-sahran.cooling  { color: #ff7b5c; }
  #custom-sahran.off,
  #custom-sahran.watching { opacity: 0.55; }
`
}

func runUninstall() error {
	if err := sysctl("disable", "--now", "sahran.service"); err != nil {
		return fmt.Errorf("service could not be stopped: %w", err)
	}
	_ = os.Remove(unitPath())
	_ = os.Remove(installBinPath())
	_ = sysctl("daemon-reload")
	fmt.Println("sahran removed. Your settings are still in", filepath.Dir(configPath()))
	return nil
}
