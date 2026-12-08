package main

import (
	"embed"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

//go:embed web/index.html
var webFS embed.FS

func (e *Engine) routes() *http.ServeMux {
	mux := http.NewServeMux()
	var writes sync.Mutex

	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, e.Snapshot())
	})
	mux.HandleFunc("POST /api/mode", func(w http.ResponseWriter, r *http.Request) {
		writes.Lock()
		defer writes.Unlock()
		var body struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := e.SetMode(body.Mode); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]string{"mode": body.Mode})
	})
	mux.HandleFunc("POST /api/dismiss", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid JSON"})
			return
		}
		n, err := e.DismissName(body.Name)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]int{"ignored": n})
	})
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, e.getCfg())
	})
	mux.HandleFunc("POST /api/config", func(w http.ResponseWriter, r *http.Request) {
		writes.Lock()
		defer writes.Unlock()
		c := e.getCfg() // start from current so missing fields keep their values
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&c); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid JSON"})
			return
		}
		if c.HotspotConn != "" && c.HotspotConn == c.PreferredConn {
			writeJSON(w, 400, map[string]string{"error": "Hotspot and home Wi-Fi must be two different connections."})
			return
		}
		if err := e.SetConfig(c); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, e.getCfg())
	})
	mux.HandleFunc("GET /api/connections", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, listConns())
	})

	return mux
}

func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
}

func (e *Engine) webServer(addr string, api http.Handler, browser *browserAuth) *http.Server {
	index, _ := webFS.ReadFile("web/index.html")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	})
	mux.HandleFunc("POST /auth/bootstrap", func(w http.ResponseWriter, r *http.Request) {
		if r.Host != addr || r.Header.Get("Origin") != "http://"+addr {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden bootstrap origin"})
			return
		}
		var body struct {
			Ticket string `json:"ticket"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid bootstrap request"})
			return
		}
		if session := browser.redeem(body.Ticket, time.Now()); session != "" {
			writeJSON(w, http.StatusOK, map[string]string{"session": session})
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "dashboard launch expired; run sahran ui again"})
	})
	mux.Handle("/api/", api)
	return newServer(addr, guard(mux, addr, e.apiToken, browser))
}

// The local listener checks the peer's user ID before admitting a connection.
func localServer(socket, addr string, api http.Handler, browser *browserAuth) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	mux.HandleFunc("POST /local/dashboard", func(w http.ResponseWriter, r *http.Request) {
		launch, err := browser.issue("http://"+addr, time.Now())
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"url": launch})
	})
	_, port, _ := net.SplitHostPort(addr)
	return newServer(socket, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Sahran-Port", port)
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	}))
}

// The browser needs an explicit credential on every API request. The custom
// POST header and exact Origin check also reject cross-site form submissions.
func guard(next http.Handler, addr, token string, browser *browserAuth) http.Handler {
	_, expectedPort, _ := net.SplitHostPort(addr)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		host, port, err := net.SplitHostPort(r.Host)
		if err != nil || port != expectedPort || (host != "127.0.0.1" && host != "localhost" && host != "::1") {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden host"})
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden origin"})
			return
		}
		if r.Method == http.MethodPost && r.Header.Get("X-Sahran") != "1" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "missing X-Sahran header"})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") &&
			!tokenMatches(r.Header.Get("X-Sahran-Token"), token) &&
			!(r.Host == addr && browser.authorized(r.Header.Get("X-Sahran-Session"), time.Now())) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
