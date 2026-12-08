package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"
)

var httpc = &http.Client{
	Timeout:   4 * time.Second,
	Transport: &http.Transport{DialContext: dialProfile, DisableKeepAlives: true},
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// api talks to the running daemon.
func api(method, path string, body, out any) error {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, "http://sahran"+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpc.Do(req)
	if err != nil {
		return profileError(profileDir(), loadConfig().Port, serviceProfile())
	}
	defer resp.Body.Close()
	if active, err := strconv.Atoi(resp.Header.Get("X-Sahran-Port")); err == nil {
		if configured := loadConfig().Port; configured != active {
			fmt.Fprintf(os.Stderr, "sahran: profile %q is running on port %d (config says %d). Restart that daemon to apply the configured port.\n", profileDir(), active, configured)
		}
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error == "" {
			e.Error = resp.Status // non-JSON rejection (e.g. from a proxy)
		}
		return fmt.Errorf("daemon said: %s", e.Error)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func fetchStatus() (Status, error) {
	var s Status
	err := api("GET", "/api/status", nil, &s)
	return s, err
}
