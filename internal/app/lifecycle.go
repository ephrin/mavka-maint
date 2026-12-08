package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

func acquire(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another instance is active")
	}
	return f, nil
}
func release(f *os.File) { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }

func (a *App) endpoint() string { return fmt.Sprintf("http://127.0.0.1:%d", a.Config.Port) }

func localHTTP(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("HTTP redirects are disabled") }}
}

func (a *App) health(ctx context.Context) error {
	key, err := a.key()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", a.endpoint()+"/v1/models", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := localHTTP(2 * time.Second).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("local model is not ready: HTTP %d", res.StatusCode)
	}
	return nil
}

func (a *App) control(ctx context.Context, method, path string) error {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(a.State, "control.sock"))
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, method, "http://mavka"+path, nil)
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("supervisor returned HTTP %d", res.StatusCode)
	}
	return nil
}

func (a *App) start(ctx context.Context) error {
	if err := a.setup(); err != nil {
		return err
	}
	if a.control(ctx, "GET", "/status") == nil {
		return a.waitReady(ctx)
	}
	if a.Config.Runner == "" {
		return errors.New("missing llama-server; install the cached compatible runner, then set runner in " + a.ConfigPath)
	}
	if i, err := os.Stat(a.Config.Model); err != nil || !i.Mode().IsRegular() {
		return fmt.Errorf("missing local GGUF model: %s; restore the verified file from your cache (no download attempted)", a.Config.Model)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(a.State, "runner.log"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(exe, "__serve")
	cmd.Stdout = log
	cmd.Stderr = log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	start := time.Now()
	timer := time.NewTicker(250 * time.Millisecond)
	defer timer.Stop()
	deadline := time.NewTimer(90 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case err := <-done:
			// A concurrent start can win the supervisor lock.
			if a.control(ctx, "GET", "/status") == nil {
				return a.waitReady(ctx)
			}
			return fmt.Errorf("runner startup failed (%v); see %s", err, log.Name())
		case <-timer.C:
			if a.control(ctx, "GET", "/status") == nil && a.health(ctx) == nil {
				fmt.Fprintf(os.Stderr, "Mavka model ready at %s (%.2fs).\n", a.endpoint(), time.Since(start).Seconds())
				return nil
			}
		case <-deadline.C:
			a.control(context.Background(), "POST", "/stop")
			return fmt.Errorf("model startup timed out; see %s", log.Name())
		case <-ctx.Done():
			a.control(context.Background(), "POST", "/stop")
			return ctx.Err()
		}
	}
}

func (a *App) waitReady(ctx context.Context) error {
	deadline, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	for {
		if err := a.health(deadline); err == nil {
			fmt.Fprintln(os.Stderr, "Mavka model is ready.")
			return nil
		}
		select {
		case <-deadline.Done():
			return deadline.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (a *App) serve(ctx context.Context) error {
	lock, err := acquire(filepath.Join(a.State, "runner.lock"))
	if err != nil {
		return err
	}
	defer release(lock)
	sock := filepath.Join(a.State, "control.sock")
	if err = os.Remove(sock); err != nil && !os.IsNotExist(err) {
		return err
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	defer ln.Close()
	defer os.Remove(sock)
	if err = os.Chmod(sock, 0600); err != nil {
		return err
	}
	args := []string{"--model", a.Config.Model, "--host", "127.0.0.1", "--port", fmt.Sprint(a.Config.Port), "--ctx-size", fmt.Sprint(a.Config.Context), "--parallel", "1", "--gpu-layers", "all", "--offline", "--no-mmproj", "--no-webui", "--jinja", "--reasoning", "off", "--api-key-file", filepath.Join(a.State, "api-key"), "--log-verbosity", "2"}
	cmd, err := sandboxCommand(a.Config.Runner, args...)
	if err != nil {
		return err
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err = cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stop := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			w.WriteHeader(405)
			return
		}
		io.WriteString(w, "running\n")
	})
	mux.HandleFunc("/stop", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			w.WriteHeader(405)
			return
		}
		select {
		case stop <- struct{}{}:
		default:
		}
		io.WriteString(w, "stopping\n")
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second}
	defer srv.Close()
	go srv.Serve(ln)
	select {
	case err := <-done:
		return err
	case <-stop:
	case <-ctx.Done():
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
	return nil
}

func (a *App) stop(ctx context.Context) error {
	if err := a.control(ctx, "POST", "/stop"); err != nil {
		if _, stat := os.Stat(a.State); os.IsNotExist(stat) {
			fmt.Println("Mavka model is stopped.")
			return nil
		}
		lock, lockErr := acquire(filepath.Join(a.State, "runner.lock"))
		if lockErr != nil {
			return fmt.Errorf("supervisor unavailable but runner lock is held: %w", err)
		}
		release(lock)
		fmt.Println("Mavka model is stopped.")
		return nil
	}
	for i := 0; i < 60; i++ {
		lock, err := acquire(filepath.Join(a.State, "runner.lock"))
		if err == nil {
			release(lock)
			fmt.Println("Mavka model stopped.")
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return errors.New("model has not stopped after 15 seconds")
}
