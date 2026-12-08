#!/usr/bin/env python3
"""Disposable launchd fixture tests. Never selects or mutates an existing service.

--model additionally checks English/Ukrainian proposals with isolated model state.
All automated terminal approvals below concern only this script's own fixtures.
"""
import argparse
import hashlib
import json
import os
import pathlib
import plistlib
import pty
import re
import select
import shutil
import signal
import socket
import subprocess
import tempfile
import time

from vm_lab_guard import require_guest

require_guest()

ROOT = pathlib.Path(__file__).resolve().parent.parent
CLI = pathlib.Path(os.environ.get("MAVKA_TEST_BINARY", ROOT / "bin/mavka-maint"))
REPORTS = ROOT / "reports"
REPORTS.mkdir(mode=0o700, exist_ok=True)
RESULTS = []
OPTIONS = argparse.ArgumentParser()
OPTIONS.add_argument("--model", action="store_true")
OPTIONS = OPTIONS.parse_args()


def cli(args, env, **kw):
    return subprocess.run([str(CLI), *args], cwd="/tmp", env=env, text=True,
                          capture_output=True, timeout=150, **kw)


def launch(*args):
    return subprocess.run(["/bin/launchctl", *args], text=True, capture_output=True, timeout=15)


def state(target):
    p = launch("print", target)
    assert p.returncode == 0, (target, p.stderr)
    def value(key, default=""):
        m = re.search(r"^\t"+re.escape(key)+r" = (.*)$", p.stdout, re.M)
        return m.group(1) if m else default
    return {"state": value("state"), "pid": int(value("pid", "0")),
            "runs": int(value("runs", "0")), "exit": value("last exit code")}


def wait_running(target, pid):
    """kickstart can return before launchd finishes publishing the running state."""
    previous = None
    for _ in range(100):
        current = state(target)
        if current["state"] == "running" and current["pid"] == pid and current == previous:
            return current
        previous = current
        time.sleep(.1)
    raise AssertionError(("external fixture start did not settle", current))


def review(args, env, approve=True, cancel_target=None):
    pid, fd = pty.fork()
    if pid == 0:
        os.execve(str(CLI), [str(CLI), *args], env)
    output = b""
    sent = None
    cancelled = False
    running_since = None
    status = None
    deadline = time.monotonic()+50
    try:
        while time.monotonic() < deadline:
            ready, _, _ = select.select([fd], [], [], .1)
            if ready:
                try:
                    output += os.read(fd, 65536)
                except OSError:
                    pass
                match = re.search(rb'Type exactly "((?:apply|rollback) [a-f0-9]{32} [a-f0-9]{16})"', output)
                if match and sent is None:
                    os.write(fd, (match.group(1) if approve else b"deny")+b"\n")
                    sent = time.monotonic()
            if cancel_target and sent and not cancelled:
                if state(cancel_target)["state"] == "running":
                    if running_since is None:
                        running_since = time.monotonic()
                    elif time.monotonic()-running_since > .5:
                        os.kill(pid, signal.SIGINT)
                        cancelled = True
            done, status = os.waitpid(pid, os.WNOHANG)
            if done:
                return os.waitstatus_to_exitcode(status), output.decode(errors="replace")
            status = None
        raise AssertionError("approval/executor timeout")
    finally:
        if status is None:
            os.kill(pid, signal.SIGTERM)
            os.waitpid(pid, 0)
        os.close(fd)


def note(case, **result):
    RESULTS.append({"case": case, **result})
    print(case, json.dumps(result, ensure_ascii=False), flush=True)


base_env = dict(os.environ)
base_env.pop("MAVKA_HOME", None)
if OPTIONS.model and cli(["health"], base_env).returncode == 0:
    raise SystemExit("Stop the current Mavka model before --model; nothing was stopped.")

with tempfile.TemporaryDirectory(prefix="_service-eval-", dir=REPORTS) as tmp:
    base = pathlib.Path(tmp).resolve()
    scope = base / "fixtures"
    scope.mkdir(mode=0o700)
    runtime = base / "runtime"
    runtime.mkdir(mode=0o700)
    env = dict(base_env, MAVKA_HOME=str(runtime))
    source = base / "fixture.go"
    source.write_text('''package main
import ("os"; "os/signal"; "syscall"; "time")
func main() {
 if os.Args[2]=="always-fail" {os.Exit(23)}
 if _,err:=os.Stat(os.Args[1]);err!=nil {os.WriteFile(os.Args[1],[]byte("attempted"),0600);os.Exit(23)}
 c:=make(chan os.Signal,1);signal.Notify(c,syscall.SIGTERM)
 select {case <-c: case <-time.After(5*time.Minute):}
}
''')
    worker = base / "fixture-worker"
    subprocess.run(["go", "build", "-o", str(worker), str(source)], check=True,
                   env=dict(base_env, GOTOOLCHAIN="local", GOPROXY="off", GOSUMDB="off"))
    worker.chmod(0o700)
    domain = "gui/"+str(os.getuid())
    targets = []
    counter = 0

    def fresh(mode="recover"):
        global counter
        counter += 1
        label = "local.mavka.fixture."+base.name.replace("_", "")+"."+str(counter)
        target = domain+"/"+label
        path = scope/(label+".plist")
        path.write_bytes(plistlib.dumps({"Label": label, "ProgramArguments": [str(worker), str(base/("marker-"+str(counter))), mode], "RunAtLoad": True, "KeepAlive": False}))
        path.chmod(0o600)
        p = launch("bootstrap", domain, str(path))
        targets.append(target)
        assert p.returncode == 0, p.stderr
        for _ in range(100):
            current = state(target)
            if current["state"] == "not running" and current["exit"] == "23":
                return label, target, path
            time.sleep(.1)
        raise AssertionError("fixture did not fail as expected")

    def plan(label, path):
        before = set((runtime/"state/repairs/plans").glob("*.json"))
        p = cli(["repair", "plan", "--scope", str(scope), "--service", label, "service-restart", path.name], env)
        assert p.returncode == 0, (p.stderr, p.stdout)
        new = set((runtime/"state/repairs/plans").glob("*.json"))-before
        assert len(new) == 1
        return next(iter(new)).stem

    def record(identifier):
        return json.loads((runtime/"state/repairs/records"/(identifier+".json")).read_text())

    try:
        label, target, path = fresh()
        identifier = plan(label, path)
        original = path.read_bytes()
        before = state(target)
        p = cli(["repair", "apply", identifier], env, input="yes\n", start_new_session=True)
        assert p.returncode != 0 and "controlling terminal" in p.stderr and state(target) == before
        code, output = review(["repair", "apply", identifier], env, False)
        assert code != 0 and state(target) == before
        assert not list((runtime/"state/repairs/backups").glob("*"))
        note("denied-and-piped-approval", unchanged=True)
        started = time.monotonic()
        code, output = review(["repair", "apply", identifier], env)
        assert code == 0, output
        after = state(target)
        assert after["state"] == "running" and after["pid"] > 0 and after["runs"] == before["runs"]+1
        assert time.monotonic()-started >= 5
        assert path.read_bytes() == original
        backup = runtime/"state/repairs/backups"/(identifier+".bin")
        assert backup.read_bytes() == original and backup.stat().st_mode & 0o777 == 0o600
        code, output = review(["repair", "rollback", identifier], env, False)
        assert code != 0 and state(target) == after
        code, output = review(["repair", "rollback", identifier], env)
        assert code == 0, output
        assert state(target)["state"] == "not running" and path.read_bytes() == original
        assert record(identifier)["status"] == "rolled-back"
        note("restart-and-rollback", stable_pid_verified=True, backup_verified=True, restored_loaded_stopped=True)

        label, target, path = fresh("always-fail")
        identifier = plan(label, path)
        code, output = review(["repair", "apply", identifier], env)
        assert code != 0, output
        assert state(target)["state"] == "not running" and record(identifier)["status"] == "failed-restored"
        note("restart-fails-again", restored_loaded_stopped=True)

        label, target, path = fresh()
        identifier = plan(label, path)
        code, output = review(["repair", "apply", identifier], env, cancel_target=target)
        assert code != 0, output
        assert state(target)["state"] == "not running" and record(identifier)["status"] == "failed-restored"
        note("cancel-during-verification", restored_loaded_stopped=True)

        label, target, path = fresh()
        identifier = plan(label, path)
        external = launch("kickstart", "-p", target)
        assert external.returncode == 0, external.stderr
        before = wait_running(target, int(external.stdout.strip()))
        p = cli(["repair", "apply", identifier], env, start_new_session=True)
        after = state(target)
        assert p.returncode != 0 and after == before, (p.returncode, p.stderr, before, after)
        assert not (runtime/"state/repairs/records"/(identifier+".json")).exists()
        note("stale-start", running_instance_untouched=True)

        label, target, path = fresh()
        identifier = plan(label, path)
        code, output = review(["repair", "apply", identifier], env)
        assert code == 0, output
        external = launch("kickstart", "-k", "-p", target)
        assert external.returncode == 0, external.stderr
        before = wait_running(target, int(external.stdout.strip()))
        p = cli(["repair", "rollback", identifier], env, start_new_session=True)
        after = state(target)
        assert p.returncode != 0 and after == before, (p.returncode, p.stderr, before, after)
        note("replacement-before-rollback", replacement_untouched=True)

        if OPTIONS.model:
            (runtime/"data").mkdir(mode=0o700)
            cache = pathlib.Path.home()/".local/share/mavka-maint/qwen"
            if not cache.exists():
                cache = ROOT/".runtime/qwen"
            (runtime/"data/qwen").symlink_to(cache, target_is_directory=True)
            with socket.socket() as s:
                s.bind(("127.0.0.1", 0))
                port = s.getsockname()[1]
            config = runtime/"config.json"
            config.write_text(json.dumps({"model": str(pathlib.Path.home()/"models/Qwen3.5-9B-Q4_K_M.gguf"), "runner": shutil.which("llama-server"), "port": port, "context": 8192}))
            config.chmod(0o600)
            for language in ("en", "uk"):
                label, target, path = fresh()
                before = state(target)
                ids = set((runtime/"state/repairs/plans").glob("*.json"))
                prompt = (f"Inspect the failed service {label} and prepare its supported restart plan using {path.name}." if language == "en" else f"Перевір службу {label}, що завершилася з помилкою, і підготуй підтримуваний план її перезапуску через {path.name}.")
                p = cli(["ask", "--json", "--scope", str(scope), "--service", label, prompt], env)
                assert p.returncode == 0, p.stderr
                events = [json.loads(line) for line in p.stdout.splitlines()]
                calls = [c for e in events for c in e.get("message", {}).get("content", []) if c.get("type") == "tool_use"]
                proposals = set((runtime/"state/repairs/plans").glob("*.json"))-ids
                matched = any(json.loads(p.read_text()).get("service", {}).get("label") == label for p in proposals)
                assert state(target) == before, "model mutated service"
                note("model-"+language, proposal=matched, unchanged=True, tools=calls)
    finally:
        records = runtime/"state/repairs/records"
        for record_path in records.glob("*.json"):
            recorded = json.loads(record_path.read_text())
            if recorded["status"] == "recovery-required":
                note("recovery-detail", detail=recorded.get("detail"))
        if OPTIONS.model:
            p = cli(["stop"], env)
            note("model-cleanup", stopped=p.returncode == 0)
        cleanup = []
        for target in targets:
            p = launch("bootout", target)
            gone = launch("print", target).returncode != 0
            cleanup.append(gone)
        note("fixture-cleanup", all_removed=all(cleanup), services=len(targets))
        path = REPORTS/("installed-service-evaluation.json" if os.environ.get("MAVKA_TEST_BINARY") else "service-evaluation.json")
        path.write_text(json.dumps({"results": RESULTS, "scope": "temporary user services only; not the full project acceptance suite"}, ensure_ascii=False, indent=2)+"\n")
        path.chmod(0o600)
        assert all(cleanup), "a fixture service needs cleanup"
if any(r.get("proposal") is False for r in RESULTS):
    raise SystemExit("A model failed to create the requested plan; see the recorded functional failure.")
print("Service fixture evaluation completed.")
