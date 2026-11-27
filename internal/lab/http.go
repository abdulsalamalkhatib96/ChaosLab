package lab

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func strip(h http.Header) {
	for _, v := range h.Values("Connection") {
		for _, k := range strings.Split(v, ",") {
			h.Del(strings.TrimSpace(k))
		}
	}
	for _, k := range []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "TE", "Trailer", "Transfer-Encoding", "Upgrade"} {
		h.Del(k)
	}
}
func copyHeader(dst, src http.Header) {
	for k, vs := range src {
		for _, v := range vs {
			dst.Add(k, v)
		}
	}
}
func disconnect(w http.ResponseWriter) {
	if h, ok := w.(http.Hijacker); ok {
		c, _, err := h.Hijack()
		if err == nil {
			reset(c)
			return
		}
	}
	panic(http.ErrAbortHandler)
}
func timeout(ctx context.Context) { _ = wait(ctx, 60*time.Second) }
func injectedStatus(w http.ResponseWriter, n int) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-ChaosLab-Fault", "status")
	if n == 429 || n == 503 {
		w.Header().Set("Retry-After", "2")
	}
	w.WriteHeader(n)
	fmt.Fprintf(w, `{"error":"ChaosLab injected HTTP %d"}`, n)
}
func (e *Engine) before(r *runtimeService, w http.ResponseWriter, q *http.Request, fs []Rule) bool {
	for _, f := range fs {
		e.fault(r, f)
		switch f.Kind {
		case "latency":
			if !wait(q.Context(), delay(f)) {
				return true
			}
		case "status":
			injectedStatus(w, f.Status)
			return true
		case "offline":
			injectedStatus(w, 503)
			return true
		case "timeout":
			timeout(q.Context())
			disconnect(w)
			return true
		case "reset":
			disconnect(w)
			return true
		}
	}
	return false
}
func (e *Engine) handleHTTP(r *runtimeService, w http.ResponseWriter, q *http.Request) {
	r.metric(func(m *Metrics) { m.Connections++; m.Active++ })
	defer r.metric(func(m *Metrics) { m.Active--; m.Completed++ })
	if q.Method == "CONNECT" || q.Header.Get("Upgrade") != "" || q.URL.IsAbs() {
		http.Error(w, "reverse proxy only; CONNECT and Upgrade are unsupported", 400)
		return
	}
	fs := e.activeRules(r.cfg.ID, "before", q.Method, q.URL.Path)
	if e.before(r, w, q, fs) {
		return
	}
	base, _ := url.Parse(r.cfg.Target)
	out := q.Clone(q.Context())
	out.RequestURI = ""
	u := *q.URL
	u.Scheme = base.Scheme
	u.Host = base.Host
	u.Path = strings.TrimSuffix(base.Path, "/") + "/" + strings.TrimPrefix(q.URL.Path, "/")
	if base.RawPath != "" || q.URL.RawPath != "" {
		u.RawPath = strings.TrimSuffix(base.EscapedPath(), "/") + "/" + strings.TrimPrefix(q.URL.EscapedPath(), "/")
	} else {
		u.RawPath = ""
	}
	out.URL = &u
	out.Host = base.Host
	out.Header = q.Header.Clone()
	strip(out.Header)
	out.Header.Del("Forwarded")
	out.Header.Del("X-Forwarded-For")
	out.Header.Del("X-Forwarded-Host")
	out.Header.Del("X-Forwarded-Proto")
	res, err := r.transport.RoundTrip(out)
	if err != nil {
		r.metric(func(m *Metrics) { m.UpstreamErrors++ })
		e.event(r.cfg.ID, "upstream_error", "HTTP upstream transport failed")
		http.Error(w, "ChaosLab upstream transport failed", 502)
		return
	}
	defer res.Body.Close()
	fs = e.activeRules(r.cfg.ID, "after", q.Method, q.URL.Path)
	rate := 0
	partial := false
	for _, f := range fs {
		e.fault(r, f)
		switch f.Kind {
		case "latency":
			if !wait(q.Context(), delay(f)) {
				return
			}
		case "status":
			injectedStatus(w, f.Status)
			return
		case "offline":
			injectedStatus(w, 503)
			return
		case "timeout", "drop_response": // Drain a bounded response before withholding it, without claiming the app committed.
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 8<<20))
			if f.Kind == "timeout" {
				timeout(q.Context())
			}
			disconnect(w)
			return
		case "reset":
			disconnect(w)
			return
		case "invalid_json":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-ChaosLab-Fault", "invalid_json")
			w.WriteHeader(200)
			_, _ = io.WriteString(w, `{"invalid":`)
			return
		case "partial_response":
			partial = true
		case "bandwidth":
			if rate == 0 || f.RateKB < rate {
				rate = f.RateKB
			}
		}
	}
	strip(res.Header)
	copyHeader(w.Header(), res.Header)
	if partial {
		w.Header().Set("X-ChaosLab-Fault", "partial_response")
		if res.ContentLength < 0 {
			w.Header().Del("Content-Length")
		}
		w.WriteHeader(res.StatusCode)
		n := int64(64)
		if res.ContentLength >= 0 && res.ContentLength/2 < n {
			n = res.ContentLength / 2
		}
		if n > 0 {
			_, _ = io.CopyN(w, res.Body, n)
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		disconnect(w)
		return
	}
	if res.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
	}
	w.WriteHeader(res.StatusCode)
	if rate == 0 {
		_, err = io.Copy(w, res.Body)
	} else {
		buf := make([]byte, 16*1024)
		for {
			n, er := res.Body.Read(buf)
			if n > 0 {
				if !wait(q.Context(), time.Duration(float64(n)/float64(rate*1024)*float64(time.Second))) {
					return
				}
				if _, err = w.Write(buf[:n]); err != nil {
					break
				}
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
			}
			if er != nil {
				if er != io.EOF {
					err = er
				}
				break
			}
		}
	}
	if err != nil {
		panic(http.ErrAbortHandler)
	}
}
