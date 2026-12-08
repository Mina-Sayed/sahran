# Security policy

## Reporting a vulnerability

Please do **not** open a public issue. Use GitHub's private vulnerability reporting
(Security tab > Report a vulnerability). We aim to reply within 7 days.

## What sahran touches

- It runs as your user (never root) and only sends signals to your own processes.
- The dashboard listens on `127.0.0.1` only, rejects unknown `Host` headers, and requires a custom header on writes.
- It runs `systemd-inhibit`, `systemctl suspend`, `nmcli`, `powerprofilesctl` and `notify-send`, using fixed command arguments or values passed as individual arguments. The sleep-lock helper uses a fixed shell script with no user input.
- The installer downloads release archives over HTTPS and verifies them against `checksums.txt`.

## Local authentication

The daemon rotates a random 256-bit HTTP API token at startup and stores it in a mode-0600 file under the user's configuration directory. HTTP API reads and writes require that token or a browser session header. The API checks the loopback Host and port, rejects mismatched Origins, and requires an explicit custom header on POSTs.

The CLI uses a profile-specific Unix socket and checks peer user IDs on both ends. A dashboard launch creates a private temporary HTML file for the browser. The file hands off a single-use, 45-second ticket through a fragment that the dashboard removes immediately. The HTTP API token stays out of this flow. The dashboard uses an origin-scoped, 12-hour tab session with no cookies. Restarting the daemon revokes all tickets and sessions and rotates the HTTP API token.

Keep the API token private. Run the dashboard on loopback. Software already running under your own Linux user has access to that user's local files and socket.
