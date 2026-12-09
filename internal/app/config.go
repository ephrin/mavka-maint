package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const Version = "0.6.0"
const ModelSHA256 = "03b74727a860a56338e042c4420bb3f04b2fec5734175f4cb9fa853daf52b7e8"

type Config struct {
	Model   string `json:"model"`
	Runner  string `json:"runner"`
	Port    int    `json:"port"`
	Context int    `json:"context"`
}

type App struct {
	Home, State, Data, ConfigPath string
	Config                        Config
}

func load() (*App, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	a := &App{Home: home, State: filepath.Join(home, ".local/state/mavka-maint"), Data: filepath.Join(home, ".local/share/mavka-maint"), ConfigPath: filepath.Join(home, ".config/mavka-maint/config.json")}
	// A single isolated root supports repeatable integration tests and portable installs.
	if root := os.Getenv("MAVKA_HOME"); root != "" {
		if !filepath.IsAbs(root) {
			return nil, errors.New("MAVKA_HOME must be absolute")
		}
		a.State = filepath.Join(root, "state")
		a.Data = filepath.Join(root, "data")
		a.ConfigPath = filepath.Join(root, "config.json")
	}
	a.Config = Config{Model: filepath.Join(home, "models/Qwen3.5-9B-Q4_K_M.gguf"), Port: 28173, Context: 8192}
	a.Config.Runner, _ = exec.LookPath("llama-server")
	if b, e := os.ReadFile(a.ConfigPath); e == nil {
		if e = json.Unmarshal(b, &a.Config); e != nil {
			return nil, fmt.Errorf("invalid config: %w", e)
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	if a.Config.Port < 1024 || a.Config.Port > 65535 {
		return nil, errors.New("port must be 1024..65535")
	}
	if a.Config.Context < 2048 || a.Config.Context > 8192 {
		return nil, errors.New("baseline context must be 2048..8192 tokens")
	}
	if !filepath.IsAbs(a.Config.Model) {
		return nil, errors.New("model must be an absolute local file path")
	}
	if a.Config.Runner != "" && !filepath.IsAbs(a.Config.Runner) {
		return nil, errors.New("runner must be an absolute file path")
	}
	return a, nil
}

func privateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	i, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("not a private directory: %s", path)
	}
	return os.Chmod(path, 0700)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".mavka-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(path))
}

func syncDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func (a *App) setup() error {
	for _, p := range []string{a.State, a.Data, filepath.Dir(a.ConfigPath)} {
		if err := privateDir(p); err != nil {
			return err
		}
	}
	if _, err := os.Stat(a.ConfigPath); os.IsNotExist(err) {
		if err = writeJSON(a.ConfigPath, a.Config); err != nil {
			return err
		}
	}
	keypath := filepath.Join(a.State, "api-key")
	if _, err := os.Lstat(keypath); os.IsNotExist(err) {
		b := make([]byte, 32)
		if _, err = rand.Read(b); err != nil {
			return err
		}
		f, err := os.OpenFile(keypath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = f.WriteString(hex.EncodeToString(b))
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func (a *App) key() (string, error) {
	i, err := os.Lstat(filepath.Join(a.State, "api-key"))
	if err != nil {
		return "", err
	}
	if !i.Mode().IsRegular() || i.Mode().Perm()&0077 != 0 {
		return "", errors.New("api-key must be an owner-only regular file")
	}
	b, err := os.ReadFile(filepath.Join(a.State, "api-key"))
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(string(b))
	if len(key) != 64 {
		return "", errors.New("invalid local api-key")
	}
	return key, nil
}

func cleanEnv() []string {
	// No inherited proxy, provider credentials, LLAMA_ARG_ overrides, or preload hooks.
	env := []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8"}
	if h, err := os.UserHomeDir(); err == nil {
		env = append(env, "HOME="+h)
	}
	if t := os.Getenv("TMPDIR"); t != "" {
		env = append(env, "TMPDIR="+t)
	}
	return env
}

func sandboxCommand(program string, args ...string) (*exec.Cmd, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("live execution is currently verified only on macOS")
	}
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil {
		return nil, errors.New("missing sandbox-exec; offline network enforcement unavailable")
	}
	profile := `(version 1) (allow default) (deny network*) (allow network-outbound (remote ip "localhost:*")) (allow network-inbound (local ip "localhost:*")) (allow network-bind (local ip "localhost:*")) (allow network* (local unix-socket) (remote unix-socket))`
	cmd := exec.Command("/usr/bin/sandbox-exec", append([]string{"-p", profile, program}, args...)...)
	cmd.Env = cleanEnv()
	return cmd, nil
}
