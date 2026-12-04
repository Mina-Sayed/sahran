# Security policy

## Reporting a vulnerability

Please do **not** open a public issue. Use GitHub's private vulnerability reporting
(Security tab > Report a vulnerability). We aim to reply within 7 days.

## What sahran touches

- It runs as your user (never root) and only sends signals to your own processes.
- The dashboard listens on `127.0.0.1` only, rejects unknown `Host` headers, and requires a custom header on writes.
- It runs `systemd-inhibit`, `systemctl suspend`, `nmcli`, `powerprofilesctl` and `notify-send`, always with fixed arguments (no shell).
- The installer downloads release archives over HTTPS and verifies them against `checksums.txt`.

## Local authentication

The daemon rotates a random 256-bit token at startup and stores it in a mode-0600 file under the user's configuration directory. All API reads and writes require it. The CLI reads it from disk; browser users authenticate with `sahran token` and the dashboard prompt (Alt+A to reauthenticate). Never put the token into a URL, issue, screenshot or shell argument. The dashboard is not intended to be exposed on a network or reverse proxy. This is not a security boundary against malicious software already running as your own user.

Process pausing now uses Linux pidfds on AMD64/ARM64 and a private boot-scoped recovery journal. It refuses unsafe PID-only signalling and skips recovery on a different boot. The daemon and recovery command are mutually exclusive. A narrow race with independently stopped processes is still possible, so do not configure critical applications as pause targets.
