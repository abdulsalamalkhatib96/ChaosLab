package lab

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Service struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Listen   int    `json:"listen"`
	Target   string `json:"target"`
}
type Rule struct {
	ID          string `json:"id"`
	Service     string `json:"service"`
	Kind        string `json:"kind"`
	Phase       string `json:"phase"`
	Direction   string `json:"direction"`
	Probability int    `json:"probability"`
	DelayMS     int    `json:"delay_ms"`
	JitterMS    int    `json:"jitter_ms"`
	Status      int    `json:"status"`
	RateKB      int    `json:"rate_kb"`
	Method      string `json:"method"`
	Path        string `json:"path"`
}
type Step struct {
	Name    string `json:"name"`
	Seconds int    `json:"seconds"`
	Rules   []Rule `json:"rules"`
}
type Assertion struct {
	Kind     string `json:"kind"`
	Service  string `json:"service"`
	Path     string `json:"path"`
	Expected int64  `json:"expected"`
}
type Scenario struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Steps      []Step      `json:"steps"`
	Assertions []Assertion `json:"assertions"`
}
type Config struct {
	Services  []Service  `json:"services"`
	Scenarios []Scenario `json:"scenarios"`
}
type Event struct {
	Time    time.Time `json:"time"`
	Service string    `json:"service"`
	Kind    string    `json:"kind"`
	Detail  string    `json:"detail"`
}
type Metrics struct {
	Connections    int64 `json:"connections"`
	Active         int64 `json:"active"`
	Faults         int64 `json:"faults"`
	UpstreamErrors int64 `json:"upstream_errors"`
	Completed      int64 `json:"completed"`
}
type Check struct {
	Kind     string `json:"kind"`
	Service  string `json:"service"`
	Expected int64  `json:"expected"`
	Actual   int64  `json:"actual"`
	Passed   bool   `json:"passed"`
	Detail   string `json:"detail"`
}
type Run struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Status  string     `json:"status"`
	Step    string     `json:"step"`
	Started time.Time  `json:"started"`
	Ends    time.Time  `json:"ends"`
	Checks  []Check    `json:"checks"`
	Ended   *time.Time `json:"ended,omitempty"`
}
type ServiceState struct {
	Service
	Running bool    `json:"running"`
	Metrics Metrics `json:"metrics"`
}
type Snapshot struct {
	Services    []ServiceState `json:"services"`
	Rules       []Rule         `json:"rules"`
	Scenarios   []Scenario     `json:"scenarios"`
	Events      []Event        `json:"events"`
	Run         *Run           `json:"run"`
	ManualUntil *time.Time     `json:"manual_until,omitempty"`
}

var idRE = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func validID(s string) bool { return idRE.MatchString(s) }
func (s Service) Validate() error {
	if !validID(s.ID) || strings.TrimSpace(s.Name) == "" || len(s.Name) > 100 {
		return errors.New("invalid service ID or name")
	}
	if s.Listen < 1024 || s.Listen > 65535 {
		return errors.New("listen port must be 1024–65535")
	}
	if s.Protocol == "http" {
		u, e := url.Parse(s.Target)
		if e != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
			return errors.New("target must be an HTTP(S) URL without credentials, query or fragment")
		}
		if u.Port() != "" {
			if _, e = net.LookupPort("tcp", u.Port()); e != nil {
				return errors.New("invalid target port")
			}
		}
	} else if s.Protocol == "tcp" {
		h, p, e := net.SplitHostPort(s.Target)
		if e != nil || h == "" || p == "" {
			return errors.New("TCP target must be host:port")
		}
		if _, e = net.LookupPort("tcp", p); e != nil {
			return errors.New("invalid target port")
		}
	} else {
		return errors.New("protocol must be http or tcp")
	}
	return nil
}
func (s Service) Host() string {
	if s.Protocol == "http" {
		u, _ := url.Parse(s.Target)
		if u != nil {
			return u.Hostname()
		}
	}
	h, _, _ := net.SplitHostPort(s.Target)
	return h
}
func (r Rule) Validate(s Service) error {
	if !validID(r.ID) || r.Service != s.ID {
		return errors.New("invalid rule or service ID")
	}
	if r.Probability < 0 || r.Probability > 100 || r.DelayMS < 0 || r.DelayMS > 60000 || r.JitterMS < 0 || r.JitterMS > 60000 || r.RateKB < 0 || r.RateKB > 1000000 {
		return errors.New("invalid probability, delay or bandwidth")
	}
	if r.Kind == "latency" && r.DelayMS+r.JitterMS == 0 {
		return errors.New("latency must be positive")
	}
	if r.Kind == "bandwidth" && r.RateKB < 1 {
		return errors.New("bandwidth must be positive")
	}
	if len(r.Path) > 500 || len(r.Method) > 16 || (r.Path != "" && !strings.HasPrefix(r.Path, "/")) {
		return errors.New("invalid path or method filter")
	}
	switch r.Kind {
	case "latency", "timeout", "reset", "offline", "bandwidth":
	case "status", "invalid_json", "drop_response", "partial_response":
		if s.Protocol != "http" {
			return errors.New("fault requires HTTP")
		}
	default:
		return errors.New("unknown fault kind")
	}
	if r.Kind == "status" && (r.Status < 400 || r.Status > 599) {
		return errors.New("HTTP status must be 400–599")
	}
	if s.Protocol == "http" {
		if r.Phase != "before" && r.Phase != "after" {
			return errors.New("HTTP phase must be before or after")
		}
		if (r.Kind == "invalid_json" || r.Kind == "drop_response" || r.Kind == "partial_response" || r.Kind == "bandwidth") && r.Phase != "after" {
			return errors.New("fault requires after-response phase")
		}
	} else if r.Direction != "both" && r.Direction != "upstream" && r.Direction != "downstream" {
		return errors.New("TCP direction must be both/upstream/downstream")
	}
	return nil
}
func validateConfig(c Config) error {
	if len(c.Services) > 100 || len(c.Scenarios) > 100 {
		return errors.New("workspace limit exceeded")
	}
	sm := map[string]Service{}
	ports := map[int]bool{}
	for _, s := range c.Services {
		if e := s.Validate(); e != nil {
			return e
		}
		if _, ok := sm[s.ID]; ok || ports[s.Listen] {
			return errors.New("duplicate service ID or port")
		}
		sm[s.ID] = s
		ports[s.Listen] = true
	}
	for _, s := range c.Services {
		if isLocal(s.Host()) {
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
			if ports[n] {
				return fmt.Errorf("target port %d points to a managed proxy; loops are forbidden", n)
			}
		}
	}
	ids := map[string]bool{}
	for _, sc := range c.Scenarios {
		if !validID(sc.ID) || strings.TrimSpace(sc.Name) == "" || ids[sc.ID] || len(sc.Steps) == 0 || len(sc.Steps) > 100 || len(sc.Assertions) > 100 {
			return errors.New("invalid or duplicate scenario")
		}
		ids[sc.ID] = true
		total := 0
		for _, st := range sc.Steps {
			if st.Seconds < 1 || st.Seconds > 3600 || len(st.Rules) > 100 {
				return errors.New("invalid step duration or rule count")
			}
			total += st.Seconds
			seen := map[string]bool{}
			for _, r := range st.Rules {
				s, ok := sm[r.Service]
				if !ok || seen[r.ID] {
					return errors.New("missing service or duplicate rule ID")
				}
				seen[r.ID] = true
				if e := r.Validate(s); e != nil {
					return e
				}
			}
		}
		if total > 3600 {
			return errors.New("scenario duration exceeds one hour")
		}
		for _, a := range sc.Assertions {
			s, ok := sm[a.Service]
			if !ok || a.Expected < 0 {
				return errors.New("invalid assertion service or expected value")
			}
			switch a.Kind {
			case "faults_min", "errors_max", "completed_min":
			case "http_status":
				if s.Protocol != "http" || !strings.HasPrefix(a.Path, "/") || strings.HasPrefix(a.Path, "//") || strings.ContainsAny(a.Path, "\r\n") || a.Expected < 100 || a.Expected > 599 {
					return errors.New("invalid HTTP probe")
				}
			default:
				return errors.New("unknown assertion kind")
			}
		}
	}
	return nil
}
func loadConfig(path string) (Config, error) {
	c := Config{Services: []Service{}, Scenarios: []Scenario{}}
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return c, nil
	}
	if e != nil {
		return c, e
	}
	if e = json.Unmarshal(b, &c); e != nil {
		return c, e
	}
	return c, validateConfig(c)
}
func saveConfig(path string, c Config) error {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	b, e := json.MarshalIndent(c, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".chaoslab-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func isLocal(h string) bool {
	return strings.EqualFold(h, "localhost") || (net.ParseIP(h) != nil && net.ParseIP(h).IsLoopback())
}
