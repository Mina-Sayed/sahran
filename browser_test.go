package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDashboardBootstrap(t *testing.T) {
	e := testEngine(t)
	auth := newBrowserAuth()
	t.Cleanup(auth.close)
	const addr = "127.0.0.1:7878"
	const origin = "http://" + addr
	api := e.routes()
	web := e.webServer(addr, api, auth).Handler
	local := localServer("unused", addr, api, auth).Handler
	req := func(handler http.Handler, method, path, host, requestOrigin, session, body string, csrf bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		if requestOrigin != "" {
			r.Header.Set("Origin", requestOrigin)
		}
		if csrf {
			r.Header.Set("X-Sahran", "1")
		}
		r.Header.Set("X-Sahran-Session", session)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	assertStatus := func(w *httptest.ResponseRecorder, want int) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("status = %d, want %d", w.Code, want)
		}
	}
	assertStatus(req(web, "POST", "/local/dashboard", addr, origin, "", "", true), 404)
	assertStatus(req(web, "GET", "/api/config", addr, "", "", "", false), 401)
	assertStatus(req(web, "POST", "/api/config", addr, origin, "", "{}", true), 401)
	assertStatus(req(web, "GET", "/api/connections", addr, "", "", "", false), 401)
	w := req(local, "POST", "/local/dashboard", "sahran", "", "", "", false)
	assertStatus(w, 200)
	var result struct{ URL string }
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal("invalid launcher response")
	}
	fileURL, err := url.Parse(result.URL)
	if err != nil || fileURL.Scheme != "file" || fileURL.Fragment != "" || fileURL.RawQuery != "" {
		t.Fatal("expected a private file URL containing no credential")
	}
	path := fileURL.Path
	for entry, perm := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		if info, err := os.Stat(entry); err != nil || info.Mode().Perm() != perm {
			t.Fatalf("launcher entry permissions should be %o: %v", perm, err)
		}
	}
	content, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(content), e.apiToken) {
		t.Fatal("launcher read failed or it contains the API token")
	}
	_, after, ok := strings.Cut(string(content), "#bootstrap=")
	if !ok {
		t.Fatal("expected browser-only bootstrap fragment")
	}
	ticket, _, _ := strings.Cut(after, `"`)
	body := fmt.Sprintf(`{"ticket":%q}`, ticket)
	assertStatus(req(web, "POST", "/auth/bootstrap", addr, "http://127.0.0.1:9999", "", body, true), 403)
	assertStatus(req(web, "POST", "/auth/bootstrap", addr, "", "", body, true), 403)
	assertStatus(req(web, "POST", "/auth/bootstrap", addr, origin, "", body, false), 403)
	w = req(web, "POST", "/auth/bootstrap", addr, origin, "", body, true)
	assertStatus(w, 200)
	var redeemed struct{ Session string }
	if err := json.Unmarshal(w.Body.Bytes(), &redeemed); err != nil || redeemed.Session == "" {
		t.Fatal("bootstrap did not issue a session")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("launcher file was not deleted after redemption")
	}
	assertStatus(req(web, "POST", "/auth/bootstrap", addr, origin, "", body, true), 401)
	assertStatus(req(web, "GET", "/api/status", addr, "", redeemed.Session, "", false), 200)
	assertStatus(req(web, "GET", "/api/status", "127.0.0.1:9999", "", redeemed.Session, "", false), 403)
	assertStatus(req(web, "POST", "/api/mode", addr, "https://other.test", redeemed.Session, `{"mode":"off"}`, true), 403)
	assertStatus(req(web, "POST", "/api/mode", addr, origin, redeemed.Session, `{"mode":"off"}`, false), 403)
	assertStatus(req(web, "POST", "/api/mode", addr, origin, redeemed.Session, `{"mode":"off"}`, true), 200)

	restarted := e.webServer(addr, api, newBrowserAuth()).Handler
	assertStatus(req(restarted, "GET", "/api/status", addr, "", redeemed.Session, "", false), 401)
}

func TestBootstrapExpiryAndConcurrentRedemption(t *testing.T) {
	auth := newBrowserAuth()
	t.Cleanup(auth.close)
	now := time.Now()
	auth.tickets["expired"] = browserCredential{now.Add(-time.Second), func() {}}
	auth.tickets["valid"] = browserCredential{now.Add(bootstrapTTL), func() {}}
	if auth.redeem("expired", now) != "" {
		t.Fatal("expired ticket accepted")
	}
	var success atomic.Int32
	var group sync.WaitGroup
	for i := 0; i < 20; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if session := auth.redeem("valid", now); session != "" {
				success.Add(1)
				if !auth.authorized(session, now) || auth.authorized(session, now.Add(sessionTTL)) {
					t.Error("incorrect session expiry")
				}
			}
		}()
	}
	group.Wait()
	if success.Load() != 1 {
		t.Fatalf("successful redemptions = %d", success.Load())
	}
}

func TestProfileDiscovery(t *testing.T) {
	e := testEngine(t)
	selected := profileDir()
	cfg := defaultConfig()
	cfg.Port = 17878 // A configured change does not move the running listener.
	if err := cfg.save(); err != nil {
		t.Fatal(err)
	}
	socket := profileSocket(selected)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	auth := newBrowserAuth()
	t.Cleanup(auth.close)
	db := localServer(socket, "127.0.0.1:7878", e.routes(), auth)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = db.Serve(userListener{listener})
	}()
	t.Cleanup(func() { _ = db.Close(); <-done })
	var launch struct{ URL string }
	if _, err := fetchStatus(); err != nil {
		t.Fatal(err)
	}
	if err := api("POST", "/local/dashboard", nil, &launch); err != nil || launch.URL == "" {
		t.Fatal("CLI did not discover the running profile")
	}
	other := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", other)
	if _, err := dialProfile(context.Background(), "", ""); err == nil {
		t.Fatal("different profile connected to the running daemon")
	}
	message := profileError(profileDir(), cfg.Port, selected).Error()
	if !strings.Contains(message, other) || !strings.Contains(message, selected) ||
		!strings.Contains(message, "17878") || !strings.Contains(message, "XDG_CONFIG_HOME") {
		t.Fatal("profile mismatch lacks actionable context")
	}
}

func TestBrowserLaunchFallbackAndInstallerInstructions(t *testing.T) {
	const target = "file:///tmp/private/dashboard.html"
	var calls []string
	err := launchDashboard(target, func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "chromium" {
			return nil
		}
		return fmt.Errorf("launcher unavailable")
	})
	if err != nil || strings.Join(calls, "\n") != "omarchy-launch-webapp "+target+"\nchromium --app="+target {
		t.Fatal("unexpected launcher fallback")
	}
	if err := launchDashboard(target, func(string, ...string) error {
		return fmt.Errorf("launcher unavailable")
	}); err == nil || strings.Contains(err.Error(), target) {
		t.Fatal("expected launcher error without private URL")
	}
	if got := desktopInstructions(true, true); !strings.Contains(got, "omarchy plugin add") || strings.Contains(got, "Waybar") {
		t.Fatal("Omarchy should prefer its native integration")
	}
	if got := desktopInstructions(false, true); !strings.Contains(got, "custom/sahran") {
		t.Fatal("missing Waybar instructions")
	}
	if desktopInstructions(false, false) != "" {
		t.Fatal("unexpected bar instructions for a generic desktop")
	}
}
