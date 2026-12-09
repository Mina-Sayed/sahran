package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestSanitize(t *testing.T) {
	c := defaultConfig()
	c.Mode = "banana"
	c.MaxTemp = 500
	c.ResumeTemp = 500
	c.AgentProcs = []string{" claude ", "", "claude", "codex"}
	c.CheckAddr = "8.8.8.8"
	c.sanitize()
	if c.Mode != "auto" || c.MaxTemp != 105 || c.ResumeTemp >= c.MaxTemp {
		t.Fatalf("bad clamp: %+v", c)
	}
	if len(c.AgentProcs) != 2 || c.AgentProcs[0] != "claude" {
		t.Fatalf("bad list: %v", c.AgentProcs)
	}
	if c.CheckAddr != "8.8.8.8:443" {
		t.Fatalf("bad addr: %s", c.CheckAddr)
	}
}

func TestDescribe(t *testing.T) {
	c := defaultConfig()
	cases := []struct {
		mode            string
		hold, lid, cool bool
		agents          []string
		want            string
	}{
		{"off", false, false, false, nil, "off"},
		{"auto", false, false, false, nil, "watching"},
		{"auto", true, true, false, []string{"claude"}, "awake"},
		{"auto", false, true, true, []string{"claude"}, "cooling"},
	}
	for _, tc := range cases {
		c.Mode = tc.mode
		got, _, _ := describe(c, tc.hold, tc.lid, tc.cool, false, tc.agents, 60, 80)
		if got != tc.want {
			t.Errorf("%+v: got %s want %s", tc, got, tc.want)
		}
	}
}

func TestSplitNM(t *testing.T) {
	n, ty := splitNM(`Cafe\: Guest:802-11-wireless`)
	if n != "Cafe: Guest" || ty != "802-11-wireless" {
		t.Fatalf("got %q %q", n, ty)
	}
}

func TestRenderTUI(t *testing.T) {
	s := Status{Mode: "auto", State: "awake", Headline: "Awake.", Detail: "x", TempC: 50, MaxTemp: 85, Agents: []string{"claude"}}
	out := renderTUI(s, nil)
	if !strings.Contains(out, "claude") || !strings.Contains(out, "Always awake") {
		t.Fatal("render missing content")
	}
}

func TestOnHotspot(t *testing.T) {
	cfg := defaultConfig()
	cfg.HotspotConn, cfg.PreferredConn = "MyPhone", "HomeWiFi"
	cases := []struct {
		active []string
		want   bool
	}{
		{[]string{"MyPhone"}, true},
		{[]string{"HomeWiFi"}, false},
		{[]string{"MyPhone", "HomeWiFi"}, false}, // both listed: we are home
		{[]string{"lo"}, false},
		{nil, false},
	}
	for _, tc := range cases {
		if got := onHotspot(cfg, tc.active); got != tc.want {
			t.Errorf("%v: got %v want %v", tc.active, got, tc.want)
		}
	}
	cfg.PreferredConn = ""
	if !onHotspot(cfg, []string{"MyPhone"}) {
		t.Error("hotspot without a preferred connection should count as on hotspot")
	}
}

func TestSanitizeSameConnection(t *testing.T) {
	c := defaultConfig()
	c.HotspotConn, c.PreferredConn = "X", "X"
	c.sanitize()
	if c.PreferredConn != "" {
		t.Fatal("preferred must differ from hotspot")
	}
}

func TestParseStat(t *testing.T) {
	// comm may contain spaces and parentheses
	line := "4242 (my (weird) agent) S 1 4242 4242 34816 4242 4194304 100 0 0 0 1 2 0 0 20 0 1 0 987654 1000 100 18446744073709551615"
	comm, state, start, ok := parseStat(line)
	if !ok || comm != "my (weird) agent" || state != 'S' || start != 987654 {
		t.Fatalf("got %q %c %d %v", comm, state, start, ok)
	}
	if _, _, _, ok := parseStat("garbage"); ok {
		t.Fatal("garbage should not parse")
	}
}

func TestFindAgents(t *testing.T) {
	args := map[int][]string{
		1: {"codex"},
		2: {"codex", "app-server"},
		3: {"opencode"},
		4: {"node", "/usr/lib/node_modules/.bin/gemini", "--x"},
		5: {"claude"},
		6: {"aider"},
	}
	readArgs = func(pid int) []string { return args[pid] }
	defer func() { readArgs = cmdArgs }()

	procs := []proc{
		{1, "codex", 'S', 10},
		{2, "codex", 'S', 20},    // helper: ignored by argument
		{3, "opencode", 'Z', 30}, // zombie: nothing is running
		{4, "node", 'S', 40},     // interpreter running gemini
		{5, "claude", 'T', 50},   // stopped with Ctrl-Z
		{6, "aider", 'S', 60},    // dismissed by the user
		{7, "bash", 'S', 70},
	}
	names := []string{"claude", "codex", "opencode", "gemini", "aider"}
	got := findAgents(procs, names, []string{"app-server"}, map[int]uint64{6: 60})
	if len(got) != 2 || got[0].Name != "codex" || got[0].PID != 1 || got[1].Name != "gemini" {
		t.Fatalf("unexpected: %+v", got)
	}
	// a reused pid with a different start time is not dismissed
	got = findAgents([]proc{{6, "aider", 'S', 61}}, names, nil, map[int]uint64{6: 60})
	if len(got) != 1 {
		t.Fatalf("reused pid must count again: %+v", got)
	}
	if n := agentNames(findAgents(procs, names, nil, nil)); len(n) != 3 || n[0] != "codex" {
		t.Fatalf("names: %v", n)
	}
}

func testEngine(t *testing.T) *Engine {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir) // keep save() off the real config
	cfg := defaultConfig()
	cfg.Notify = false
	e := newEngine(cfg)
	e.apiToken = strings.Repeat("a", 64)
	return e
}

func testServer(e *Engine) *http.Server {
	return e.webServer("127.0.0.1:7878", e.routes(), newBrowserAuth())
}

func doReq(e *Engine, method, target, host, body string, header bool) *httptest.ResponseRecorder {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	r.Host = host
	r.Header.Set("X-Sahran-Token", e.apiToken)
	if header && method == http.MethodPost {
		r.Header.Set("X-Sahran", "1")
	}
	w := httptest.NewRecorder()
	testServer(e).Handler.ServeHTTP(w, r)
	return w
}

func errOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("content-type = %q, want JSON", ct)
	}
	var m map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("body is not JSON: %v (%q)", err, w.Body.String())
	}
	return m["error"]
}

func TestGuardRejectsBadHost(t *testing.T) {
	e := testEngine(t)
	w := doReq(e, "GET", "/api/status", "evil.com", "", false)
	if w.Code != 403 || errOf(t, w) != "forbidden host" {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
	w = doReq(e, "GET", "/api/status", "127.0.0.1:7878", "", false)
	if w.Code != 200 {
		t.Fatalf("loopback must pass, got %d", w.Code)
	}
}

func TestGuardRequiresHeaderOnPost(t *testing.T) {
	e := testEngine(t)
	w := doReq(e, "POST", "/api/mode", "127.0.0.1:7878", `{"mode":"on"}`, false)
	if w.Code != 403 || errOf(t, w) != "missing X-Sahran header" {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
}

func TestModeAPI(t *testing.T) {
	fakeInhibit(t, passThroughInhibit)
	e := testEngine(t)
	t.Cleanup(e.shutdown)
	t.Setenv("SAHRAN_FAKE_LID", filepath.Join(t.TempDir(), "missing-lid"))
	w := doReq(e, "POST", "/api/mode", "localhost:7878", `{"mode":"banana"}`, true)
	if w.Code != 400 || errOf(t, w) == "" {
		t.Fatalf("bad mode must fail with a reason, got %d %q", w.Code, w.Body.String())
	}
	w = doReq(e, "POST", "/api/mode", "localhost:7878", `not json`, true)
	if w.Code != 400 {
		t.Fatalf("invalid JSON must fail, got %d", w.Code)
	}
	w = doReq(e, "POST", "/api/mode", "localhost:7878", `{"mode":"on"}`, true)
	if w.Code != 200 {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
	// Status mirrors the last tick, like the real daemon: tick once (fast,
	// CheckAddr points at a closed port) and the new mode must show up.
	e.mu.Lock()
	e.cfg.CheckAddr = "127.0.0.1:9"
	e.mu.Unlock()
	e.tick()
	w = doReq(e, "GET", "/api/status", "localhost:7878", "", false)
	var s Status
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || s.Mode != "on" {
		t.Fatalf("status = %+v, err = %v", s, err)
	}
}

func TestDismissAPI(t *testing.T) {
	e := testEngine(t)
	w := doReq(e, "POST", "/api/dismiss", "127.0.0.1:7878", `{"name":"nope"}`, true)
	if w.Code != 400 || errOf(t, w) == "" {
		t.Fatalf("unknown agent must fail with a reason, got %d %q", w.Code, w.Body.String())
	}
}

func TestConfigAPIRejectsSameConnection(t *testing.T) {
	e := testEngine(t)
	w := doReq(e, "POST", "/api/config", "127.0.0.1:7878",
		`{"hotspot_conn":"X","preferred_conn":"X"}`, true)
	if w.Code != 400 || errOf(t, w) == "" {
		t.Fatalf("same connection must fail with a reason, got %d %q", w.Code, w.Body.String())
	}
}

func TestNetStepOnlineStatus(t *testing.T) {
	fakeNMCLI(t, "exit 0")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	e := testEngine(t)
	cfg := defaultConfig()
	cfg.CheckAddr = ln.Addr().String()
	e.netStep(cfg, true)
	if !e.net.Online {
		t.Fatal("local listener must count as online")
	}
}

func fakeNMCLI(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nmcli"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func TestNetStepFailoverIsBackground(t *testing.T) {
	fakeNMCLI(t, `
case "$*" in
	"-t -f NAME,TYPE connection show --active") printf 'Home:802-11-wireless\n' ;;
	"connection up id TestPhone") printf '%s' "$*" > "$SAHRAN_TEST_NMCLI_CALL" ;;
	*) exit 1 ;;
esac
`)
	calls := filepath.Join(t.TempDir(), "nmcli-calls")
	t.Setenv("SAHRAN_TEST_NMCLI_CALL", calls)
	e := testEngine(t)
	t.Cleanup(e.shutdown)
	cfg := e.getCfg()
	cfg.HotspotConn = "TestPhone"
	cfg.CheckAddr = "127.0.0.1:9" // closed: refused at once, no 2s wait
	cfg.NetFails = 1
	e.cfg = cfg
	start := time.Now()
	e.netStep(cfg, true)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("netStep blocked the loop for %v", d)
	}
	if e.net.Online || !e.net.HotspotSet {
		t.Fatalf("bad net status: %+v", e.net)
	}
	e.netWG.Wait()
	data, err := os.ReadFile(calls)
	if err != nil || string(data) != "connection up id TestPhone" {
		t.Fatalf("expected configured hotspot activation, got %q (%v)", data, err)
	}

	// A queued operation with outdated settings must leave the adapter alone.
	if err := os.Remove(calls); err != nil {
		t.Fatal(err)
	}
	e.cfg.HotspotConn = "OtherPhone"
	e.tryHotspot(cfg)
	e.netWG.Wait()
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatal("attempted to activate the old hotspot after settings changed")
	}
}

func TestReturnHomeUsesConfiguredProfile(t *testing.T) {
	fakeNMCLI(t, `
case "$*" in
	"-g 802-11-wireless.ssid connection show id Home WiFi") printf 'Home SSID\n' ;;
	"-t -f SSID device wifi list --rescan yes") printf 'Other SSID\nHome SSID\n' ;;
	"connection up id Home WiFi")
		[ "$#" -eq 4 ] && printf '%s' "$4" > "$SAHRAN_TEST_NMCLI_CALL" ;;
	*) exit 1 ;;
esac
`)
	calls := filepath.Join(t.TempDir(), "nmcli-calls")
	t.Setenv("SAHRAN_TEST_NMCLI_CALL", calls)
	e := testEngine(t)
	t.Cleanup(e.shutdown)
	e.cfg.HotspotConn = "TestPhone"
	e.cfg.PreferredConn = "Home WiFi"
	e.tryReturnHome(e.getCfg())
	e.netWG.Wait()
	data, err := os.ReadFile(calls)
	if err != nil || string(data) != "Home WiFi" {
		t.Fatalf("expected configured home profile as a single argument, got %q (%v)", data, err)
	}
}

func TestReturnHomeRetriesWhenHotspotActivationIsStillRunning(t *testing.T) {
	fakeNMCLI(t, `
case "$*" in
	"-t -f NAME,TYPE connection show --active") printf 'TestPhone:802-11-wireless\n' ;;
	*) exit 1 ;;
esac
`)
	e := testEngine(t)
	t.Cleanup(e.shutdown)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	cfg := e.getCfg()
	cfg.HotspotConn = "TestPhone"
	cfg.PreferredConn = "Home"
	cfg.CheckAddr = listener.Addr().String()
	e.cfg = cfg
	e.netBusy.Store(true)
	e.netStep(cfg, true)
	if !e.lastReturn.IsZero() {
		t.Fatal("an in-progress hotspot switch must not consume the next home scan")
	}
}

func TestDefaultAgentKnowledge(t *testing.T) {
	c := defaultConfig()
	for _, n := range []string{"claude", "codex", "opencode", "t3code", "claude-desktop"} {
		if !contains(c.AgentProcs, n) {
			t.Errorf("default agent_procs is missing %q", n)
		}
	}
	// helpers that outlive the session must never count by default
	for _, a := range []string{"app-server", "serve"} {
		if !contains(c.IgnoreArgs, a) {
			t.Errorf("default ignore_args is missing %q", a)
		}
	}
}

func TestFindAgentsSkipsHelpers(t *testing.T) {
	args := map[int][]string{
		1: {"/home/mina/.opencode/bin/opencode"},
		2: {"/home/mina/.opencode/bin/opencode", "serve", "--service"},
		3: {"/home/mina/.opencode/bin/opencode", "serve", "--hostname=127.0.0.1", "--port=45071"},
		4: {"codex"},
		5: {"/home/mina/.codex/packages/app-server-daemon/releases/0.162.1/bin/codex", "app-server", "--managed-daemon"},
		6: {"/usr/lib/t3code-nightly/t3code", "--ozone-platform=wayland"},
		7: {"/usr/lib/claude-desktop/claude-desktop", "--type=renderer"},
	}
	readArgs = func(pid int) []string { return args[pid] }
	defer func() { readArgs = cmdArgs }()

	c := defaultConfig()
	procs := []proc{
		{1, "opencode", 'S', 11},
		{2, "opencode", 'S', 12}, // lingering serve daemon
		{3, "opencode", 'S', 13}, // app-spawned serve backend
		{4, "codex", 'S', 14},
		{5, "codex", 'S', 15}, // lingering app-server daemon
		{6, "t3code", 'S', 16},
		{7, "claude-desktop", 'S', 17},
	}
	got := findAgents(procs, c.AgentProcs, c.IgnoreArgs, nil)
	names := map[string]bool{}
	for _, a := range got {
		names[a.Name] = true
	}
	for _, want := range []string{"opencode", "codex", "t3code", "claude-desktop"} {
		if !names[want] {
			t.Errorf("%s should be detected", want)
		}
	}
	if len(got) != 4 {
		t.Fatalf("helpers must not count, got %+v", got)
	}
}

func TestConcurrentModePersistence(t *testing.T) {
	e := testEngine(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := e.SetMode([]string{"auto", "off", "on"}[i%3]); err != nil {
				t.Errorf("SetMode: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if got, want := loadConfig().Mode, e.getCfg().Mode; got != want {
		t.Fatalf("disk mode %q != memory mode %q", got, want)
	}
}

func TestCorruptConfigUsesDefaults(t *testing.T) {
	testEngine(t)
	if err := os.MkdirAll(filepath.Dir(configPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath(), []byte(`{"mode":"on","port":"bad"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadConfig(); got.Mode != "auto" || got.Port != 7878 {
		t.Fatalf("partially applied invalid config: %+v", got)
	}
}

func TestAgentCommandDoesNotExposeArguments(t *testing.T) {
	readArgs = func(int) []string { return []string{"claude", "--token=private-value"} }
	defer func() { readArgs = cmdArgs }()
	got := findAgents([]proc{{123, "claude", 'S', 42}}, []string{"claude"}, nil, nil)
	if len(got) != 1 || got[0].Cmd != "claude" {
		t.Fatalf("unexpected command display: %+v", got)
	}
}

func TestServerTimeouts(t *testing.T) {
	s := testServer(testEngine(t))
	if s.ReadHeaderTimeout <= 0 || s.ReadTimeout <= 0 || s.WriteTimeout <= 0 || s.IdleTimeout <= 0 {
		t.Fatal("server timeout missing")
	}
}

func TestConfigSnapshotOwnsLists(t *testing.T) {
	e := testEngine(t)
	c := e.getCfg()
	c.AgentProcs[0] = "changed"
	if e.getCfg().AgentProcs[0] == "changed" {
		t.Fatal("snapshot shares agent list with engine")
	}
}

func TestAPIRequiresTokenForReadsAndWrites(t *testing.T) {
	e := testEngine(t)
	for _, method := range []string{"GET", "POST"} {
		r := httptest.NewRequest(method, "/api/status", nil)
		r.Host = "localhost:7878"
		r.Header.Set("X-Sahran", "1")
		w := httptest.NewRecorder()
		testServer(e).Handler.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s without token: %d", method, w.Code)
		}
	}
}

func TestAPITokenPrivateAndRotated(t *testing.T) {
	testEngine(t)
	first, err := createAPIToken()
	if err != nil {
		t.Fatal(err)
	}
	got, err := readAPIToken()
	if err != nil || got != first {
		t.Fatalf("token round trip failed: %v", err)
	}
	second, err := createAPIToken()
	if err != nil || first == second {
		t.Fatalf("token rotation failed: %v", err)
	}
	if err := os.Chmod(tokenPath(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readAPIToken(); err == nil {
		t.Fatal("accepted world-readable token")
	}
}

func TestRecoveryRejectsStaleBoot(t *testing.T) {
	testEngine(t)
	if err := os.MkdirAll(filepath.Dir(journalPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journalPath(), []byte(`{"boot_id":"stale","pids":{"1":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := recoverPaused(); err != nil || n != 0 {
		t.Fatalf("stale journal: %d %v", n, err)
	}
	if _, err := os.Stat(journalPath()); !os.IsNotExist(err) {
		t.Fatalf("stale journal remains: %v", err)
	}
}

func TestDaemonRecoveryLock(t *testing.T) {
	testEngine(t)
	lock, err := lockDaemon()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if other, err := lockDaemon(); err == nil {
		_ = other.Close()
		t.Fatal("second lock unexpectedly acquired")
	}
}

func TestPIDFDRecoveryOfOwnChild(t *testing.T) {
	testEngine(t)
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	pid := cmd.Process.Pid
	_, _, start, ok := parseStat(readTrim(filepath.Join("/proc", fmt.Sprint(pid), "stat")))
	if !ok {
		t.Fatal("cannot read test process identity")
	}
	if err := signalProcess(pid, start, syscall.Signal(0)); err != nil {
		t.Skipf("pidfd not available: %v", err)
	}
	if err := signalProcess(pid, start+1, syscall.SIGSTOP); err == nil {
		t.Fatal("signalled a mismatched process")
	}
	if err := writePaused(map[int]uint64{pid: start}); err != nil {
		t.Fatal(err)
	}
	if err := signalProcess(pid, start, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	if n, err := recoverPaused(); err != nil || n != 1 {
		t.Fatalf("recovery = %d, %v", n, err)
	}
}
