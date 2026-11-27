package lab

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func port(t *testing.T) int {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}
func makeEngine(t *testing.T, services ...Service) *Engine {
	t.Helper()
	e, err := New(filepath.Join(t.TempDir(), "config.json"), nil, 18777)
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Replace(Config{Services: services}); err != nil {
		t.Fatal(err)
	}
	for _, s := range services {
		if err = e.Start(s.ID); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(e.Emergency)
	return e
}
func rule(kind, phase string) Rule {
	return Rule{ID: "r", Service: "api", Kind: kind, Phase: phase, Direction: "both", Probability: 100, Status: 503, DelayMS: 120, RateKB: 8}
}
func TestHTTPFaults(t *testing.T) {
	var writes atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			writes.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true,"body":"abcdefghijklmnopqrstuvwxyz"}`)
	}))
	defer up.Close()
	p := port(t)
	e := makeEngine(t, Service{"api", "API", "http", p, up.URL})
	url := "http://127.0.0.1:" + fmtPort(p) + "/test"
	c := http.Client{Timeout: 2 * time.Second}
	req := func(method string) (int, error) {
		q, _ := http.NewRequest(method, url, bytes.NewBufferString("{}"))
		res, er := c.Do(q)
		if er != nil {
			return 0, er
		}
		defer res.Body.Close()
		_, er = io.ReadAll(res.Body)
		return res.StatusCode, er
	}
	if status, er := req("GET"); status != 200 || er != nil {
		t.Fatalf("baseline %d %v", status, er)
	}
	if er := e.Manual([]Rule{rule("status", "before")}, 3); er != nil {
		t.Fatal(er)
	}
	if status, er := req("POST"); status != 503 || er != nil || writes.Load() != 0 {
		t.Fatalf("before %d %v %d", status, er, writes.Load())
	}
	if er := e.Manual([]Rule{rule("drop_response", "after")}, 3); er != nil {
		t.Fatal(er)
	}
	if _, er := req("POST"); er == nil || writes.Load() != 1 {
		t.Fatalf("drop %v writes %d", er, writes.Load())
	}
	if er := e.Manual([]Rule{rule("latency", "before")}, 3); er != nil {
		t.Fatal(er)
	}
	start := time.Now()
	if status, er := req("GET"); status != 200 || er != nil || time.Since(start) < 110*time.Millisecond {
		t.Fatalf("latency %d %v", status, er)
	}
	if er := e.Manual([]Rule{rule("partial_response", "after")}, 3); er != nil {
		t.Fatal(er)
	}
	if _, er := req("GET"); er == nil {
		t.Fatal("expected truncated response")
	}
	e.Clear()
	if status, er := req("GET"); status != 200 || er != nil {
		t.Fatalf("recovery %d %v", status, er)
	}
}
func fmtPort(p int) string { return strconv.Itoa(p) }
func TestTCP(t *testing.T) {
	up, er := net.Listen("tcp", "127.0.0.1:0")
	if er != nil {
		t.Fatal(er)
	}
	defer up.Close()
	go func() {
		for {
			c, er := up.Accept()
			if er != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	p := port(t)
	e := makeEngine(t, Service{"api", "Echo", "tcp", p, up.Addr().String()})
	dial := func() (net.Conn, error) { return net.DialTimeout("tcp", "127.0.0.1:"+fmtPort(p), time.Second) }
	c, er := dial()
	if er != nil {
		t.Fatal(er)
	}
	c.SetDeadline(time.Now().Add(time.Second))
	c.Write([]byte("a"))
	b := make([]byte, 1)
	if _, er = io.ReadFull(c, b); er != nil || string(b) != "a" {
		t.Fatal(er)
	}
	c.Close()
	f := rule("latency", "")
	f.Direction = "downstream"
	if er = e.Manual([]Rule{f}, 3); er != nil {
		t.Fatal(er)
	}
	c, er = dial()
	if er != nil {
		t.Fatal(er)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(time.Second))
	start := time.Now()
	c.Write([]byte("b"))
	if _, er = io.ReadFull(c, b); er != nil || time.Since(start) < 100*time.Millisecond {
		t.Fatalf("TCP latency %v", er)
	}
	e.Emergency()
	if _, er = c.Read(b); er == nil {
		t.Fatal("connection not closed")
	}
}
func TestScenarioAndPersistence(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer up.Close()
	p := port(t)
	path := filepath.Join(t.TempDir(), "config.json")
	e, _ := New(path, nil, 18777)
	s := Service{"api", "API", "http", p, up.URL}
	c := Config{Services: []Service{s}, Scenarios: []Scenario{{ID: "test", Name: "Test", Steps: []Step{{Name: "outage", Seconds: 1, Rules: []Rule{rule("status", "before")}}}, Assertions: []Assertion{{Kind: "http_status", Service: "api", Path: "/health", Expected: 200}}}}}
	if er := e.Replace(c); er != nil {
		t.Fatal(er)
	}
	e2, er := New(path, nil, 18777)
	if er != nil || len(e2.Config().Scenarios) != 1 {
		t.Fatal("persistence", er)
	}
	if er = e.Start("api"); er != nil {
		t.Fatal(er)
	}
	defer e.Emergency()
	if er = e.RunScenario("test"); er != nil {
		t.Fatal(er)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r := e.Snapshot().Run
		if r.Status != "running" {
			if r.Status != "completed" || len(r.Checks) != 1 || !r.Checks[0].Passed || len(e.Snapshot().Rules) != 0 {
				t.Fatalf("bad result %+v", r)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("scenario did not finish")
}
func TestSafety(t *testing.T) {
	e, _ := New(filepath.Join(t.TempDir(), "config.json"), nil, 18777)
	if er := e.Replace(Config{Services: []Service{{"api", "API", "http", 19080, "https://example.com"}}}); er == nil {
		t.Fatal("nonlocal should be rejected")
	}
	if er := e.Replace(Config{Services: []Service{{"api", "API", "tcp", 19080, "127.0.0.1:19080"}}}); er == nil {
		t.Fatal("loop should be rejected")
	}
	api := API{Engine: e, Token: "secret", Host: "127.0.0.1:18777", Web: os.DirFS(t.TempDir())}
	q := httptest.NewRequest("GET", "http://127.0.0.1:18777/api/state", nil)
	w := httptest.NewRecorder()
	api.ServeHTTP(w, q)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	q.Header.Set("Authorization", "Bearer secret")
	q.Header.Set("Origin", "https://evil.example")
	w = httptest.NewRecorder()
	api.ServeHTTP(w, q)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}
