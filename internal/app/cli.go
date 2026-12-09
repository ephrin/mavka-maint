package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const help = `mavka-maint — Mavka / Мавка, local maintenance assistant

Usage: mavka-maint <command> [options]

  chat [--scope DIR] [--service LABEL] Talk in English or Ukrainian (default)
  ask [--scope DIR] [--service LABEL] [--json] "…" Ask one maintenance question
  start                         Start the local model on loopback
  stop                          Stop only Mavka's managed model process
  health                        Check the authenticated local endpoint
  doctor [--verify-model]        Check paths, runtime and model checksum
  inspect KIND [PATH]            Run a bounded read-only host diagnostic
  inspect --scope DIR read FILE  Read a scoped text file
  repair help                   Preview/apply/roll back approved repair recipes
  watch-1password [options]      Notify on diagnostic log changes (no contents read)
  alert-stream / alert-test      Native app backend; bounded JSON on stdin/stdout
  alerts help                   Configure, validate and test app rules from files
  setup                         Create local config; never download
  history-clear                 Remove abandoned temporary session records
  version                       Show executable identity
  help                          Show this help

Diagnostics: system, disk, memory, processes, services, network, list, read,
reference, stat, json-check, plist-check, text-check, service, process, ports, dns, routes,
proxies, pressure, security. Repair plans require separate terminal approval.
Ctrl-C cancels generation; /quit exits chat. Use mavka-maint stop to unload.
Config: ~/.config/mavka-maint/config.json
`

func Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		args = []string{"chat"}
	}
	if args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Print(help)
		return nil
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Printf("mavka-maint %s — Mavka / Мавка (%s/%s)\n", Version, runtime.GOOS, runtime.GOARCH)
		return nil
	}
	if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() {
		return errors.New("run mavka-maint as your normal user; root agent sessions are disabled")
	}
	// This user-run metadata watcher needs no model configuration or session.
	// It is intentionally absent from the model's MCP tools.
	if args[0] == "watch-1password" {
		return watchOnePasswordCLI(ctx, args[1:])
	}
	if args[0] == "alerts" {
		if os.Getenv("MAVKA_COMPONENT") == "model" {
			return errors.New("alert configuration is a user-run CLI, not a model tool")
		}
		return alertsCLI(args[1:], os.Stdin, os.Stdout)
	}
	if args[0] == "op-preview" {
		if len(args) != 1 || os.Getenv("MAVKA_COMPONENT") == "model" {
			return errors.New("op-preview is a fixed user-run inspection, unavailable to model sessions")
		}
		return opPreviewCLI(ctx, os.Stdout)
	}
	if args[0] == "alert-history" {
		if os.Getenv("MAVKA_COMPONENT") == "model" {
			return errors.New("event history is unavailable to model sessions")
		}
		return alertHistoryCLI(args[1:], os.Stdin, os.Stdout)
	}
	if args[0] == "alert-stream" || args[0] == "alert-test" {
		if len(args) != 1 || os.Getenv("MAVKA_COMPONENT") == "model" {
			return errors.New("alert backend is a user-run command with JSON input; unavailable to model sessions")
		}
		return alertBackend(ctx, args[0] == "alert-test", os.Stdin, os.Stdout)
	}
	a, err := load()
	if err != nil {
		return err
	}
	switch args[0] {
	case "repair":
		return a.repairCLI(ctx, args[1:])
	case "setup":
		if len(args) != 1 {
			return errors.New("setup takes no arguments")
		}
		if err = a.setup(); err != nil {
			return err
		}
		fmt.Println("Local config:", a.ConfigPath)
		return nil
	case "start":
		if len(args) != 1 {
			return errors.New("start takes no arguments")
		}
		return a.start(ctx)
	case "stop":
		if len(args) != 1 {
			return errors.New("stop takes no arguments")
		}
		return a.stop(ctx)
	case "health":
		if len(args) != 1 {
			return errors.New("health takes no arguments")
		}
		if err = a.control(ctx, "GET", "/status"); err != nil {
			return errors.New("Mavka supervisor is stopped; run mavka-maint start")
		}
		if err = a.health(ctx); err != nil {
			return err
		}
		fmt.Println("Mavka model healthy:", a.endpoint())
		return nil
	case "__serve":
		return a.serve(ctx)
	case "doctor":
		fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
		verify := fs.Bool("verify-model", false, "verify pinned SHA-256")
		if err = fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return errors.New("unexpected doctor argument")
		}
		return a.doctor(ctx, *verify)
	case "chat", "ask", "inspect", "__mcp":
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		scope := fs.String("scope", "", "specific directory for file inspection")
		service := fs.String("service", "", "exact user service permitted for restart planning")
		jsonOutput := fs.Bool("json", false, "structured Qwen output")
		if err = fs.Parse(args[1:]); err != nil {
			return err
		}
		if *service != "" && (!validServiceLabel(*service) || *scope == "") {
			return errors.New("--service requires a non-Apple user label and an explicit --scope containing its plist")
		}
		if args[0] == "__mcp" {
			return runMCP(ctx, os.Stdin, os.Stdout, *scope, *service)
		}
		if args[0] == "inspect" {
			if fs.NArg() < 1 || fs.NArg() > 2 {
				return errors.New("usage: mavka-maint inspect [--scope DIR] KIND [PATH]")
			}
			i, err := newInspector(*scope)
			if err != nil {
				return err
			}
			defer i.close()
			path := ""
			if fs.NArg() == 2 {
				path = fs.Arg(1)
			}
			s, err := i.inspect(ctx, fs.Arg(0), path)
			if s != "" {
				fmt.Println(s)
			}
			return err
		}
		prompt := strings.Join(fs.Args(), " ")
		if args[0] == "ask" && prompt == "" {
			return errors.New("ask requires a question")
		}
		return a.chat(ctx, prompt, *scope, *jsonOutput, *service)
	case "history-clear":
		if len(args) != 1 {
			return errors.New("history-clear takes no arguments")
		}
		if err = a.setup(); err != nil {
			return err
		}
		lock, err := acquire(filepath.Join(a.State, "session.lock"))
		if err != nil {
			return err
		}
		defer release(lock)
		entries, err := os.ReadDir(a.State)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(e.Name(), "session-") {
				if err = os.RemoveAll(filepath.Join(a.State, e.Name())); err != nil {
					return err
				}
			}
		}
		fmt.Println("Abandoned temporary session records removed.")
		return nil
	default:
		return fmt.Errorf("unknown command %q; run mavka-maint help", args[0])
	}
}

func (a *App) doctor(ctx context.Context, verify bool) error {
	exe, _ := os.Executable()
	fmt.Printf("mavka-maint %s\nExecutable: %s\nOS: %s/%s\nConfig: %s\nModel: %s\nEndpoint: %s (loopback only)\n", Version, exe, runtime.GOOS, runtime.GOARCH, a.ConfigPath, a.Config.Model, a.endpoint())
	var problems []string
	resolved, err := exec.LookPath("mavka-maint")
	if err != nil {
		problems = append(problems, "mavka-maint is not on PATH")
	} else {
		fmt.Println("PATH command:", resolved)
	}
	if _, err = os.Stat(a.Config.Model); err != nil {
		problems = append(problems, "model missing; restore the local GGUF file")
	}
	if a.Config.Runner == "" {
		problems = append(problems, "llama-server missing")
	} else {
		s, e := command(ctx, a.Config.Runner, "--version")
		fmt.Print(s)
		if e != nil {
			problems = append(problems, e.Error())
		}
	}
	if n, e := exec.LookPath("node"); e != nil {
		problems = append(problems, "Node.js 22+ missing")
	} else {
		s, e := command(ctx, n, "--version")
		fmt.Print("Node: ", s)
		if e != nil {
			problems = append(problems, e.Error())
		}
	}
	if _, err = os.Stat(filepath.Join(a.Data, "qwen/node_modules/@qwen-code/qwen-code/cli.js")); err != nil {
		problems = append(problems, "cached Qwen Code missing; install from the project repair cache")
	}
	cmd, e := sandboxCommand("/usr/bin/true")
	if e != nil {
		problems = append(problems, e.Error())
	} else if e = cmd.Run(); e != nil {
		problems = append(problems, "sandbox-exec unavailable: "+e.Error())
	} else {
		fmt.Println("Process network sandbox: available")
	}
	if verify {
		f, err := os.Open(a.Config.Model)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err = io.Copy(h, f); err != nil {
			return err
		}
		actual := fmt.Sprintf("%x", h.Sum(nil))
		fmt.Println("Model SHA-256:", actual)
		if actual != ModelSHA256 {
			problems = append(problems, "model checksum does not match the pinned Qwen3.5-9B Q4_K_M file")
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	fmt.Println("Ready. Use `mavka-maint ask \"Перевір використання диска\"`.")
	return nil
}
