package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

const bootstrapTTL = 45 * time.Second
const sessionTTL = 12 * time.Hour
const maxBrowserCredentials = 64

type browserCredential struct {
	expires time.Time
	cleanup func()
}

type browserAuth struct {
	mu       sync.Mutex
	tickets  map[string]browserCredential
	sessions map[string]time.Time
	closed   bool
}

func newBrowserAuth() *browserAuth {
	return &browserAuth{tickets: make(map[string]browserCredential), sessions: make(map[string]time.Time)}
}

func browserSecret() string {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		panic("cannot read system randomness")
	}
	return base64.RawURLEncoding.EncodeToString(secret[:])
}

func (a *browserAuth) issue(origin string, now time.Time) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || len(a.tickets) >= maxBrowserCredentials {
		return "", fmt.Errorf("too many pending dashboard launches; try again shortly")
	}
	key := browserSecret()
	dir, err := os.MkdirTemp("", "sahran-browser-")
	if err != nil {
		return "", fmt.Errorf("cannot create private dashboard launcher")
	}
	path := filepath.Join(dir, "dashboard.html")
	dest, _ := json.Marshal(origin + "/#bootstrap=" + key)
	html := `<!doctype html><meta charset="utf-8"><meta name="referrer" content="no-referrer"><title>Opening Sahran</title><script>location.replace(` + string(dest) + `)</script>`
	if err := os.WriteFile(path, []byte(html), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("cannot write private dashboard launcher")
	}
	timer := time.AfterFunc(bootstrapTTL, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.removeTicket(key)
	})
	a.tickets[key] = browserCredential{now.Add(bootstrapTTL), func() {
		timer.Stop()
		_ = os.RemoveAll(dir)
	}}
	return (&url.URL{Scheme: "file", Path: path}).String(), nil
}

func (a *browserAuth) removeTicket(key string) {
	if ticket, ok := a.tickets[key]; ok {
		delete(a.tickets, key)
		ticket.cleanup()
	}
}

func (a *browserAuth) close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	for key := range a.tickets {
		a.removeTicket(key)
	}
}

func (a *browserAuth) redeem(key string, now time.Time) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	ticket, exists := a.tickets[key]
	if !exists {
		return ""
	}
	a.removeTicket(key)
	if !now.Before(ticket.expires) {
		return ""
	}
	var oldestKey string
	var oldestExpiry time.Time
	for key, expiry := range a.sessions {
		if !now.Before(expiry) {
			delete(a.sessions, key)
		} else if oldestKey == "" || expiry.Before(oldestExpiry) {
			oldestKey, oldestExpiry = key, expiry
		}
	}
	if len(a.sessions) >= maxBrowserCredentials {
		delete(a.sessions, oldestKey)
	}
	session := browserSecret()
	a.sessions[session] = now.Add(sessionTTL)
	return session
}

func (a *browserAuth) authorized(session string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return now.Before(a.sessions[session])
}

func tokenMatches(got, want string) bool {
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func openDashboard() error {
	var launch struct {
		URL string `json:"url"`
	}
	if err := api("POST", "/local/dashboard", nil, &launch); err != nil {
		return err
	}
	return launchDashboard(launch.URL, func(name string, args ...string) error {
		cmd := exec.Command(name, args...)
		if err := cmd.Start(); err != nil {
			return err
		}
		// Catch launchers that fail immediately before handing the URL off.
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			return err
		case <-time.After(350 * time.Millisecond):
			return nil
		}
	})
}

func launchDashboard(fileURL string, start func(string, ...string) error) error {
	for _, command := range [][]string{
		{"omarchy-launch-webapp", fileURL},
		{"chromium", "--app=" + fileURL},
		{"google-chrome-stable", "--app=" + fileURL},
		{"brave", "--app=" + fileURL},
		{"firefox", fileURL},
		{"xdg-open", fileURL},
	} {
		if start(command[0], command[1:]...) == nil {
			return nil
		}
	}
	return fmt.Errorf("could not launch a browser. Install a supported browser and run sahran ui again")
}
