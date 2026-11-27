package lab

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
)

type API struct {
	Engine *Engine
	Token  string
	Host   string
	Web    fs.FS
}

func (a API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	if r.Host != a.Host {
		http.Error(w, "invalid host", 403)
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+a.Host {
		http.Error(w, "invalid origin", 403)
		return
	}
	if r.URL.Path == "/session" && r.Method == "GET" {
		if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
			http.Error(w, "invalid fetch site", 403)
			return
		}
		write(w, 200, map[string]string{"token": a.Token})
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		if r.Method != "GET" && r.Method != "HEAD" {
			http.Error(w, "method not allowed", 405)
			return
		}
		http.FileServer(http.FS(a.Web)).ServeHTTP(w, r)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+a.Token)) != 1 {
		write(w, 401, map[string]string{"error": "unauthorized"})
		return
	}
	var err error
	switch r.Method + " " + r.URL.Path {
	case "GET /api/state":
		write(w, 200, a.Engine.Snapshot())
		return
	case "GET /api/config":
		write(w, 200, a.Engine.Config())
		return
	case "PUT /api/config":
		var c Config
		if err = decode(w, r, &c); err == nil {
			err = a.Engine.Replace(c)
		}
	case "POST /api/start":
		var p struct {
			ID string `json:"id"`
		}
		if err = decode(w, r, &p); err == nil {
			err = a.Engine.Start(p.ID)
		}
	case "POST /api/stop":
		var p struct {
			ID string `json:"id"`
		}
		if err = decode(w, r, &p); err == nil {
			a.Engine.Stop(p.ID)
		}
	case "POST /api/manual":
		var p struct {
			Rules   []Rule `json:"rules"`
			Seconds int    `json:"seconds"`
		}
		if err = decode(w, r, &p); err == nil {
			err = a.Engine.Manual(p.Rules, p.Seconds)
		}
	case "POST /api/run":
		var p struct {
			ID string `json:"id"`
		}
		if err = decode(w, r, &p); err == nil {
			err = a.Engine.RunScenario(p.ID)
		}
	case "POST /api/clear":
		a.Engine.Clear()
	case "POST /api/emergency":
		a.Engine.Emergency()
	default:
		write(w, 404, map[string]string{"error": "route not found"})
		return
	}
	if err != nil {
		write(w, 400, map[string]string{"error": err.Error()})
		return
	}
	write(w, 200, a.Engine.Snapshot())
}
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return fmt.Errorf("application/json required")
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return e
	}
	var x any
	if d.Decode(&x) != io.EOF {
		return fmt.Errorf("extra JSON content")
	}
	return nil
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func Token() string { return uid() + uid() }
