package lab

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type runtimeService struct {
	cfg       Service
	ln        net.Listener
	server    *http.Server
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	conns     map[net.Conn]bool
	metrics   Metrics
	transport *http.Transport
}
type Engine struct {
	mu          sync.Mutex
	cfg         Config
	path        string
	allowed     map[string]bool
	services    map[string]*runtimeService
	rules       []Rule
	ruleDone    chan struct{}
	events      []Event
	run         *Run
	generation  uint64
	cancel      context.CancelFunc
	manualUntil *time.Time
	reserved    int
}

func New(path string, allowed []string, reserved int) (*Engine, error) {
	c, e := loadConfig(path)
	if e != nil {
		return nil, e
	}
	m := map[string]bool{}
	for _, h := range allowed {
		m[strings.ToLower(strings.TrimSpace(h))] = true
	}
	return &Engine{cfg: c, path: path, allowed: m, services: map[string]*runtimeService{}, rules: []Rule{}, ruleDone: make(chan struct{}), events: []Event{}, reserved: reserved}, nil
}
func (e *Engine) permitted(h string) bool { return isLocal(h) || e.allowed[strings.ToLower(h)] }
func (e *Engine) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if !e.permitted(h) {
		return nil, errors.New("target not approved")
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, h)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	var last error = errors.New("no permitted addresses")
	for _, ip := range ips {
		if isLocal(h) && !ip.IP.IsLoopback() {
			continue
		}
		c, er := d.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), p))
		if er == nil {
			return c, nil
		}
		last = er
	}
	return nil, last
}
func (e *Engine) eventLocked(s, k, d string) {
	e.events = append(e.events, Event{time.Now(), s, k, d})
	if len(e.events) > 500 {
		e.events = append([]Event(nil), e.events[len(e.events)-500:]...)
	}
}
func (e *Engine) event(s, k, d string)             { e.mu.Lock(); defer e.mu.Unlock(); e.eventLocked(s, k, d) }
func (r *runtimeService) metric(fn func(*Metrics)) { r.mu.Lock(); defer r.mu.Unlock(); fn(&r.metrics) }
func (r *runtimeService) snapshot() Metrics        { r.mu.Lock(); defer r.mu.Unlock(); return r.metrics }
func (e *Engine) Snapshot() Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	ss := []ServiceState{}
	for _, s := range e.cfg.Services {
		r := e.services[s.ID]
		st := ServiceState{Service: s, Running: r != nil}
		if r != nil {
			st.Metrics = r.snapshot()
		}
		ss = append(ss, st)
	}
	var run *Run
	if e.run != nil {
		v := *e.run
		v.Checks = append([]Check{}, v.Checks...)
		run = &v
	}
	return Snapshot{ss, append([]Rule{}, e.rules...), append([]Scenario{}, e.cfg.Scenarios...), append([]Event{}, e.events...), run, e.manualUntil}
}
func (e *Engine) Config() Config { e.mu.Lock(); defer e.mu.Unlock(); return e.cfg }
func (e *Engine) Replace(c Config) error {
	if err := validateConfig(c); err != nil {
		return err
	}
	for _, s := range c.Services {
		if !e.permitted(s.Host()) {
			return fmt.Errorf("target %s not approved; use --allow-target explicitly", s.Host())
		}
		if s.Listen == e.reserved {
			return errors.New("listen port conflicts with control server")
		}
		if isLocal(s.Host()) {
			var p string
			if s.Protocol == "http" {
				u, _ := url.Parse(s.Target)
				p = u.Port()
			} else {
				_, p, _ = net.SplitHostPort(s.Target)
			}
			n, _ := net.LookupPort("tcp", p)
			if n == e.reserved {
				return errors.New("target cannot be control server")
			}
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.services) > 0 || e.cancel != nil {
		return errors.New("stop all proxies and experiments before changing workspace")
	}
	if err := saveConfig(e.path, c); err != nil {
		return err
	}
	e.cfg = c
	e.eventLocked("", "workspace", "Workspace saved")
	return nil
}
func (e *Engine) Start(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.services[id] != nil {
		return nil
	}
	var s Service
	for _, v := range e.cfg.Services {
		if v.ID == id {
			s = v
			break
		}
	}
	if s.ID == "" {
		return errors.New("service not found")
	}
	if !e.permitted(s.Host()) || s.Listen == e.reserved || e.isControlTarget(s) {
		return errors.New("target or port not approved")
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", s.Listen))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &runtimeService{cfg: s, ln: ln, ctx: ctx, cancel: cancel, conns: map[net.Conn]bool{}}
	e.services[id] = r
	if s.Protocol == "http" {
		r.transport = &http.Transport{DialContext: e.dial, MaxIdleConns: 32, MaxIdleConnsPerHost: 8, IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 60 * time.Second, DisableCompression: true}
		r.server = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { e.handleHTTP(r, w, q) }), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 1 << 20, BaseContext: func(net.Listener) context.Context { return ctx }}
		go func() { _ = r.server.Serve(ln) }()
	} else {
		go e.serveTCP(r)
	}
	e.eventLocked(id, "proxy_started", fmt.Sprintf("Listening on 127.0.0.1:%d", s.Listen))
	return nil
}
func (r *runtimeService) close() {
	r.cancel()
	_ = r.ln.Close()
	if r.server != nil {
		_ = r.server.Close()
		r.transport.CloseIdleConnections()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for c := range r.conns {
		_ = c.Close()
	}
}
func (e *Engine) Stop(id string) {
	e.mu.Lock()
	r := e.services[id]
	delete(e.services, id)
	e.stopExperimentLocked("stopped")
	e.eventLocked(id, "proxy_stopped", "Proxy stopped; active faults cleared")
	e.mu.Unlock()
	if r != nil {
		r.close()
	}
}
func (e *Engine) Emergency() {
	e.mu.Lock()
	e.stopExperimentLocked("stopped")
	rs := e.services
	e.services = map[string]*runtimeService{}
	e.eventLocked("", "emergency_stop", "All proxies and faults stopped")
	e.mu.Unlock()
	for _, r := range rs {
		r.close()
	}
}
func (e *Engine) stopExperimentLocked(status string) {
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.generation++
	e.setRulesLocked([]Rule{})
	e.manualUntil = nil
	if e.run != nil && e.run.Status == "running" {
		n := time.Now()
		e.run.Status = status
		e.run.Ended = &n
	}
}
func (e *Engine) Clear() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopExperimentLocked("stopped")
	e.eventLocked("", "faults_cleared", "Faults disabled; proxies remain running")
}
func (e *Engine) validateRulesLocked(rules []Rule) error {
	if len(rules) > 100 {
		return errors.New("too many rules")
	}
	seen := map[string]bool{}
	for _, r := range rules {
		rs := e.services[r.Service]
		if rs == nil {
			return fmt.Errorf("start service %s first", r.Service)
		}
		if seen[r.ID] {
			return errors.New("duplicate rule ID")
		}
		seen[r.ID] = true
		if err := r.Validate(rs.cfg); err != nil {
			return err
		}
	}
	return nil
}
func (e *Engine) Manual(rules []Rule, seconds int) error {
	if seconds < 1 || seconds > 3600 || len(rules) == 0 {
		return errors.New("manual experiment needs rules and a duration of 1–3600 seconds")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.validateRulesLocked(rules); err != nil {
		return err
	}
	e.stopExperimentLocked("stopped")
	e.setRulesLocked(rules)
	until := time.Now().Add(time.Duration(seconds) * time.Second)
	e.manualUntil = &until
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	g := e.generation
	e.eventLocked("", "manual_started", fmt.Sprintf("%d rules for %ds", len(rules), seconds))
	go func() {
		if !wait(ctx, time.Until(until)) {
			return
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if g == e.generation {
			e.stopExperimentLocked("stopped")
			e.eventLocked("", "manual_expired", "Fault rules expired")
		}
	}()
	return nil
}
func (e *Engine) setRulesLocked(rules []Rule) {
	close(e.ruleDone)
	e.ruleDone = make(chan struct{})
	e.rules = rules
}
func (e *Engine) activeRules(s, phase, method, path string) []Rule {
	rules, _ := e.selectRules(s, phase, method, path)
	return rules
}
func (e *Engine) selectRules(s, phase, method, path string) ([]Rule, <-chan struct{}) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []Rule{}
	for _, r := range e.rules {
		if r.Service != s || (phase != "" && r.Phase != phase) || (r.Method != "" && !strings.EqualFold(r.Method, method)) || (r.Path != "" && !strings.HasPrefix(path, r.Path)) {
			continue
		}
		if rand.Intn(100) < r.Probability {
			out = append(out, r)
		}
	}
	return out, e.ruleDone
}
func (e *Engine) fault(r *runtimeService, f Rule) {
	r.metric(func(m *Metrics) { m.Faults++ })
	e.event(r.cfg.ID, "fault", f.Kind+" / "+f.ID)
}
func wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
func delay(r Rule) time.Duration {
	n := r.DelayMS
	if r.JitterMS > 0 {
		n += rand.Intn(2*r.JitterMS+1) - r.JitterMS
	}
	if n < 0 {
		n = 0
	}
	return time.Duration(n) * time.Millisecond
}
func uid() string {
	b := make([]byte, 12)
	if _, err := crand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func (e *Engine) RunScenario(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	var s Scenario
	for _, v := range e.cfg.Scenarios {
		if v.ID == id {
			s = v
			break
		}
	}
	if s.ID == "" {
		return errors.New("scenario not found")
	}
	if e.cancel != nil {
		return errors.New("stop the active experiment first")
	}
	base := map[string]Metrics{}
	for _, st := range s.Steps {
		if err := e.validateRulesLocked(st.Rules); err != nil {
			return err
		}
	}
	for _, a := range s.Assertions {
		r := e.services[a.Service]
		if r == nil {
			return errors.New("assertion service must be running")
		}
		base[a.Service] = r.snapshot()
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	e.generation++
	g := e.generation
	now := time.Now()
	end := now
	for _, st := range s.Steps {
		end = end.Add(time.Duration(st.Seconds) * time.Second)
	}
	e.run = &Run{ID: uid(), Name: s.Name, Status: "running", Started: now, Ends: end, Checks: []Check{}}
	e.eventLocked("", "scenario_started", s.Name)
	go e.execute(ctx, g, s, base)
	return nil
}
func (e *Engine) execute(ctx context.Context, g uint64, s Scenario, base map[string]Metrics) {
	for _, st := range s.Steps {
		e.mu.Lock()
		if g != e.generation {
			e.mu.Unlock()
			return
		}
		e.setRulesLocked(st.Rules)
		e.run.Step = st.Name
		e.eventLocked("", "step", st.Name)
		e.mu.Unlock()
		if !wait(ctx, time.Duration(st.Seconds)*time.Second) {
			return
		}
	}
	e.mu.Lock()
	if g != e.generation {
		e.mu.Unlock()
		return
	}
	e.setRulesLocked([]Rule{})
	e.run.Step = "Verifying assertions"
	e.mu.Unlock()
	checks := []Check{}
	for _, a := range s.Assertions {
		if ctx.Err() != nil {
			return
		}
		e.mu.Lock()
		r := e.services[a.Service]
		e.mu.Unlock()
		if r == nil {
			return
		}
		m := r.snapshot()
		b := base[a.Service]
		c := Check{Kind: a.Kind, Service: a.Service, Expected: a.Expected}
		switch a.Kind {
		case "faults_min":
			c.Actual = m.Faults - b.Faults
			c.Passed = c.Actual >= c.Expected
		case "errors_max":
			c.Actual = m.UpstreamErrors - b.UpstreamErrors
			c.Passed = c.Actual <= c.Expected
		case "completed_min":
			c.Actual = m.Completed - b.Completed
			c.Passed = c.Actual >= c.Expected
		case "http_status":
			q, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://127.0.0.1:%d%s", r.cfg.Listen, a.Path), nil)
			if err != nil {
				c.Detail = err.Error()
				break
			}
			client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			res, err := client.Do(q)
			if err != nil {
				c.Detail = err.Error()
				break
			}
			_ = res.Body.Close()
			c.Actual = int64(res.StatusCode)
			c.Passed = c.Actual == c.Expected
		}
		checks = append(checks, c)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if g != e.generation {
		return
	}
	status := "completed"
	for _, c := range checks {
		if !c.Passed {
			status = "failed"
		}
	}
	n := time.Now()
	e.run.Status = status
	e.run.Ended = &n
	e.run.Checks = checks
	e.run.Step = "Finished"
	e.cancel = nil
	e.eventLocked("", "scenario_"+status, s.Name)
}
func (e *Engine) serveTCP(r *runtimeService) {
	for {
		c, err := r.ln.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		if r.ctx.Err() != nil {
			r.mu.Unlock()
			c.Close()
			return
		}
		if len(r.conns) >= 256 {
			r.mu.Unlock()
			c.Close()
			continue
		}
		r.conns[c] = true
		r.metrics.Connections++
		r.metrics.Active++
		r.mu.Unlock()
		go e.tcpConn(r, c)
	}
}
func (e *Engine) tcpConn(r *runtimeService, c net.Conn) {
	defer func() {
		c.Close()
		r.mu.Lock()
		delete(r.conns, c)
		r.metrics.Active--
		r.metrics.Completed++
		r.mu.Unlock()
	}()
	fs, expires := e.selectRules(r.cfg.ID, "", "", "")
	for _, f := range fs {
		if f.Kind == "offline" && f.Direction == "both" {
			e.fault(r, f)
			return
		}
		if f.Kind == "reset" && f.Direction == "both" {
			e.fault(r, f)
			reset(c)
			return
		}
	}
	up, err := e.dial(r.ctx, "tcp", r.cfg.Target)
	if err != nil {
		r.metric(func(m *Metrics) { m.UpstreamErrors++ })
		e.event(r.cfg.ID, "upstream_error", "TCP connection failed")
		return
	}
	defer up.Close()
	_ = c.SetDeadline(time.Now().Add(15 * time.Minute))
	_ = up.SetDeadline(time.Now().Add(15 * time.Minute))
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	done := make(chan bool, 2)
	go func() { done <- e.pipe(ctx, r, up, c, "upstream", fs, expires) }()
	go func() { done <- e.pipe(ctx, r, c, up, "downstream", fs, expires) }()
	select {
	case <-ctx.Done():
	case fatal := <-done:
		if !fatal {
			select {
			case <-ctx.Done():
			case <-done:
			}
		}
	}
	c.Close()
	up.Close()
}
func reset(c net.Conn) {
	if t, ok := c.(*net.TCPConn); ok {
		_ = t.SetLinger(0)
	}
	_ = c.Close()
}
func (e *Engine) pipe(ctx context.Context, r *runtimeService, dst, src net.Conn, dir string, fs []Rule, expires <-chan struct{}) bool {
	var rate int
	var delays []Rule
	for _, f := range fs {
		if f.Direction != "both" && f.Direction != dir {
			continue
		}
		e.fault(r, f)
		switch f.Kind {
		case "latency":
			delays = append(delays, f)
		case "timeout":
			select {
			case <-ctx.Done():
				return true
			case <-expires:
			}
		case "reset":
			reset(dst)
			return true
		case "offline":
			return true
		case "bandwidth":
			if rate == 0 || f.RateKB < rate {
				rate = f.RateKB
			}
		}
	}
	buf := make([]byte, 16*1024)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			for _, f := range delays {
				if !waitFault(ctx, expires, delay(f)) {
					return true
				}
			}
			if rate > 0 && !waitFault(ctx, expires, time.Duration(float64(n)/float64(rate*1024)*float64(time.Second))) {
				return true
			}
			if _, er := dst.Write(buf[:n]); er != nil {
				return true
			}
		}
		if err != nil {
			if t, ok := dst.(*net.TCPConn); ok {
				_ = t.CloseWrite()
			}
			return err != io.EOF
		}
	}
}

func waitFault(ctx context.Context, expires <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-expires:
		return true
	case <-t.C:
		return true
	}
}

func (e *Engine) isControlTarget(s Service) bool {
	if !isLocal(s.Host()) {
		return false
	}
	var p string
	if s.Protocol == "http" {
		u, _ := url.Parse(s.Target)
		p = u.Port()
		if p == "" {
			if u.Scheme == "https" {
				p = "443"
			} else {
				p = "80"
			}
		}
	} else {
		_, p, _ = net.SplitHostPort(s.Target)
	}
	n, _ := net.LookupPort("tcp", p)
	return n == e.reserved
}
