package main

import (
	"chaoslab/internal/lab"
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed web/*
var assets embed.FS

type session struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func root() string {
	p, e := os.UserConfigDir()
	if e != nil {
		p = "."
	}
	return filepath.Join(p, "ChaosLab")
}
func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--help" || os.Args[1] == "-h") {
		_ = client([]string{"help"})
		return
	}
	if len(os.Args) > 1 && os.Args[1] != "serve" {
		if err := client(os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	args := os.Args[1:]
	if len(args) > 0 {
		args = args[1:]
	}
	f := flag.NewFlagSet("serve", flag.ExitOnError)
	port := f.Int("port", 18777, "control port (0 = automatic)")
	dir := f.String("data", root(), "workspace directory")
	allow := f.String("allow-target", "", "comma-separated explicitly approved upstream hostnames/IPs")
	f.Parse(args)
	if err := serve(*port, *dir, strings.Split(*allow, ",")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func serve(port int, dir string, allow []string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "engine.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("workspace already in use: %w", err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	defer ln.Close()
	host := ln.Addr().String()
	e, err := lab.New(filepath.Join(dir, "workspace.json"), allow, ln.Addr().(*net.TCPAddr).Port)
	if err != nil {
		return err
	}
	token := lab.Token()
	web, _ := fs.Sub(assets, "web")
	s := session{"http://" + host, token}
	b, _ := json.Marshal(s)
	path := filepath.Join(dir, "session.json")
	tmp, err := os.CreateTemp(dir, ".session-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	defer func() {
		v, _ := os.ReadFile(path)
		if string(v) == string(b) {
			os.Remove(path)
		}
	}()
	srv := &http.Server{Handler: lab.API{Engine: e, Token: token, Host: host, Web: web}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second}
	fmt.Println(s.URL)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	go func() {
		<-sig
		e.Emergency()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()
	err = srv.Serve(ln)
	if err == http.ErrServerClosed {
		return nil
	}
	e.Emergency()
	return err
}
func client(args []string) error {
	f := flag.NewFlagSet("cli", flag.ContinueOnError)
	dir := f.String("data", root(), "workspace directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	a := f.Args()
	if len(a) == 0 || a[0] == "help" || a[0] == "--help" {
		fmt.Println("chaoslab serve [--port 18777] [--data path] [--allow-target host]\nchaoslab [--data path] state|export|import FILE|start ID|stop ID|run ID|manual FILE|clear|emergency|wait [SECONDS]")
		return nil
	}
	b, err := os.ReadFile(filepath.Join(*dir, "session.json"))
	if err != nil {
		return fmt.Errorf("start chaoslab serve first: %w", err)
	}
	var s session
	if err = json.Unmarshal(b, &s); err != nil {
		return err
	}
	method, path := "GET", "/api/state"
	var body io.Reader
	switch a[0] {
	case "state", "wait":
	case "export":
		path = "/api/config"
	case "import", "manual":
		if len(a) != 2 {
			return fmt.Errorf("file required")
		}
		b, err = os.ReadFile(a[1])
		if err != nil {
			return err
		}
		body = strings.NewReader(string(b))
		if a[0] == "import" {
			method, path = "PUT", "/api/config"
		} else {
			method, path = "POST", "/api/manual"
		}
	case "start", "stop", "run":
		if len(a) != 2 {
			return fmt.Errorf("ID required")
		}
		method, path = "POST", "/api/"+a[0]
		b, _ = json.Marshal(map[string]string{"id": a[1]})
		body = strings.NewReader(string(b))
	case "clear", "emergency":
		method, path = "POST", "/api/"+a[0]
	default:
		return fmt.Errorf("unknown command %q", a[0])
	}
	call := func() (out []byte, err error) {
		q, err := http.NewRequest(method, s.URL+path, body)
		if err != nil {
			return nil, err
		}
		q.Header.Set("Authorization", "Bearer "+s.Token)
		q.Header.Set("Content-Type", "application/json")
		c := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := c.Do(q)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		out, err = io.ReadAll(res.Body)
		if err == nil && res.StatusCode >= 400 {
			err = fmt.Errorf("HTTP %d: %s", res.StatusCode, out)
		}
		return
	}
	if a[0] == "wait" {
		d := time.Minute
		if len(a) > 1 {
			d, err = time.ParseDuration(a[1] + "s")
			if err != nil {
				return err
			}
		}
		until := time.Now().Add(d)
		for time.Now().Before(until) {
			out, er := call()
			if er != nil {
				return er
			}
			var state lab.Snapshot
			if er = json.Unmarshal(out, &state); er != nil {
				return er
			}
			if state.Run != nil && state.Run.Status != "running" {
				fmt.Println(string(out))
				if state.Run.Status != "completed" {
					return fmt.Errorf("scenario %s", state.Run.Status)
				}
				return nil
			}
			time.Sleep(250 * time.Millisecond)
		}
		return fmt.Errorf("wait timed out")
	}
	out, err := call()
	if err != nil {
		return err
	}
	fmt.Print(string(out))
	return nil
}
