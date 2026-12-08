package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const repairHelp = `Usage:
  mavka-maint repair plan --scope DIR RECIPE FILE
  mavka-maint repair plan --scope DIR --service LABEL service-restart FILE.plist
  mavka-maint repair list
  mavka-maint repair show ID
  mavka-maint repair apply ID
  mavka-maint repair rollback ID
  mavka-maint repair forget ID

Recipes: private-mode, owner-write, json-bom, normalize-crlf, service-restart.
service-restart supports only a loaded, stopped, failed non-Apple user LaunchAgent
with no automatic activation. Rollback restores stopped state, not application data.
Only your own regular, single-link files <=1 MiB directly inside --scope.
The model can propose plans only. Exit chat, review and type the exact approval
phrase in your local terminal to apply or roll back. There is no --yes flag.
Plans expire after 30 minutes; changed targets require a new plan.
forget removes only an unattempted plan. Backups and executed records are retained.
`

func terminalApproval(ctx context.Context, preview, phrase string) error {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return errors.New("approval requires your controlling terminal; stdin/piped text cannot authorize a repair")
	}
	defer tty.Close()
	if _, err = fmt.Fprintf(tty, "\n%s\nType exactly %q to proceed; anything else denies: ", preview, phrase); err != nil {
		return err
	}
	type answer struct {
		line string
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		r := bufio.NewReader(io.LimitReader(tty, 256))
		s, e := r.ReadString('\n')
		done <- answer{s, e}
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case a := <-done:
		if a.err != nil {
			return errDenied
		}
		if strings.TrimSuffix(strings.TrimSuffix(a.line, "\n"), "\r") != phrase {
			return errDenied
		}
		return nil
	}
}

func (a *App) repairCLI(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Print(repairHelp)
		return nil
	}
	if args[0] == "plan" {
		fs := flag.NewFlagSet("repair plan", flag.ContinueOnError)
		scope := fs.String("scope", "", "specific repair directory")
		service := fs.String("service", "", "exact user service label authorized for planning")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return errors.New("usage: repair plan --scope DIR RECIPE FILE")
		}
		var p repairPlan
		var e repairEffect
		var err error
		if fs.Arg(0) == "service-restart" {
			p, err = a.proposeService(ctx, *scope, *service, fs.Arg(1), launchdController{})
		} else {
			if *service != "" {
				return errors.New("--service is only for service-restart")
			}
			p, e, err = a.proposeRepair(*scope, fs.Arg(0), fs.Arg(1))
		}
		if err != nil {
			return err
		}
		fmt.Print(previewRepair(p, e))
		fmt.Println("To review and apply: mavka-maint repair apply", p.ID)
		return nil
	}
	if args[0] == "list" {
		if len(args) != 1 {
			return errors.New("repair list takes no arguments")
		}
		entries, err := os.ReadDir(a.repairDir("plans"))
		if os.IsNotExist(err) {
			fmt.Println("No repair plans.")
			return nil
		}
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Type()&os.ModeSymlink != 0 || e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			id := strings.TrimSuffix(e.Name(), ".json")
			p, err := a.loadPlan(id)
			if err != nil {
				fmt.Printf("%q invalid: %s\n", id, redact(err.Error()))
				continue
			}
			status := "pending"
			var r repairRecord
			if err = a.readRepairJSON("records", id, &r); err == nil {
				status = r.Status
			}
			fmt.Printf("%s %-16q %-18s %q\n", id, status, p.Action, filepath.Join(p.Scope, p.Path))
		}
		return nil
	}
	if len(args) != 2 {
		return errors.New("expected repair show/apply/rollback/forget ID")
	}
	switch args[0] {
	case "show":
		p, err := a.loadPlan(args[1])
		if err != nil {
			return err
		}
		var r repairRecord
		if err = a.readRepairJSON("records", p.ID, &r); err == nil {
			b, _ := json.MarshalIndent(r, "", "  ")
			fmt.Println(string(b))
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		if p.Service != nil {
			c, err := a.checkedService(ctx, p, launchdController{})
			if err != nil {
				return err
			}
			fmt.Print(previewService(p, c.Spec.Arguments, false))
			return nil
		}
		i, f, _, e, err := a.checkedTarget(p, false)
		if err != nil {
			return err
		}
		defer i.close()
		defer f.Close()
		fmt.Print(previewRepair(p, e))
		return nil
	case "apply":
		p, err := a.loadPlan(args[1])
		if err != nil {
			return err
		}
		if p.Service != nil {
			return a.applyService(ctx, args[1], terminalApproval, launchdController{}, liveServicePolicy)
		}
		return a.applyRepair(ctx, args[1], terminalApproval)
	case "rollback":
		var r repairRecord
		if err := a.readRepairJSON("records", args[1], &r); err != nil {
			return err
		}
		if r.Plan.Service != nil {
			return a.rollbackService(ctx, args[1], terminalApproval, launchdController{}, liveServicePolicy)
		}
		return a.rollbackRepair(ctx, args[1], terminalApproval)
	case "forget":
		if err := a.executorOnly(); err != nil {
			return err
		}
		if !repairID.MatchString(args[1]) {
			return errors.New("invalid repair ID")
		}
		if err := a.repairStorage(); err != nil {
			return err
		}
		lock, err := acquire(filepath.Join(a.State, "repair.lock"))
		if err != nil {
			return err
		}
		defer release(lock)
		if _, err := os.Lstat(filepath.Join(a.repairDir("records"), args[1]+".json")); !os.IsNotExist(err) {
			return errors.New("executed records/backups cannot be forgotten by this command")
		}
		return os.Remove(filepath.Join(a.repairDir("plans"), args[1]+".json"))
	default:
		return errors.New("unknown repair command; run mavka-maint repair help")
	}
}

func (a *App) readBackup(id string) ([]byte, error) {
	root, err := os.OpenRoot(a.repairDir("backups"))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := openRepairLeaf(root, id+".bin", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Nlink != 1 || info.Mode().Perm() != 0600 || st.Uid != uint32(os.Getuid()) || info.Size() > repairLimit {
		return nil, errors.New("invalid backup permissions/type/size")
	}
	b, err := io.ReadAll(io.LimitReader(f, repairLimit+1))
	if len(b) > repairLimit {
		return nil, errors.New("backup too large")
	}
	return b, err
}

func (a *App) rollbackRepair(ctx context.Context, id string, approve repairApproval) error {
	if err := a.executorOnly(); err != nil {
		return err
	}
	if err := a.repairStorage(); err != nil {
		return err
	}
	lock, err := acquire(filepath.Join(a.State, "session.lock"))
	if err != nil {
		return errors.New("exit the Mavka chat before approving rollback")
	}
	defer release(lock)
	lock2, err := acquire(filepath.Join(a.State, "repair.lock"))
	if err != nil {
		return err
	}
	defer release(lock2)
	var r repairRecord
	if err = a.readRepairJSON("records", id, &r); err != nil {
		return err
	}
	p := r.Plan
	if p.Service != nil || p.Action == "service-restart" {
		return errors.New("service plans require service rollback")
	}
	if p.ID != id || p.Version != 1 || !knownAction(p.Action) || r.Status != "applied" || p.Before.Mode & ^uint32(0777) != 0 || p.Before.UID != uint32(os.Getuid()) || len(p.Before.Hash) != 64 {
		return errors.New("only a successfully applied repair can be rolled back automatically")
	}
	i, dir, err := inspectRepairScope(p.Scope)
	if err != nil {
		return err
	}
	defer i.close()
	if !p.Directory.sameIdentity(dir) {
		return errors.New("repair directory changed")
	}
	f, err := openRepair(i, p.Path, contentAction(p.Action), true)
	if err != nil {
		return err
	}
	defer f.Close()
	s, _, err := snapshot(f, contentAction(p.Action))
	if err != nil {
		return err
	}
	if !r.After.matches(s) {
		return errors.New("target changed after repair; refusing to overwrite later edits")
	}
	e := repairEffect{Mode: os.FileMode(p.Before.Mode), Content: contentAction(p.Action), Hash: p.Before.Hash}
	if e.Content {
		e.Data, err = a.readBackup(id)
		if err != nil {
			return err
		}
		if hashBytes(e.Data) != p.Before.Hash {
			return errors.New("backup checksum mismatch")
		}
	}
	preview := fmt.Sprintf("MAVKA EXECUTOR ROLLBACK REVIEW\nPlan: %s\nTarget: %q\nRestore POSIX mode: %04o -> %04o\n", id, filepath.Join(p.Scope, p.Path), r.After.Mode, p.Before.Mode)
	if e.Content {
		preview += fmt.Sprintf("Restore original %d bytes from verified private backup. SHA-256: %s\n", len(e.Data), p.Before.Hash)
	}
	preview += "Rollback restores original bytes/mode; content timestamps will change.\n"
	if approve == nil {
		return errDenied
	}
	if err = approve(ctx, preview, "rollback "+id+" "+planDigest(p)); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	i2, dir2, err := inspectRepairScope(p.Scope)
	if err != nil {
		return err
	}
	defer i2.close()
	if !p.Directory.sameIdentity(dir2) {
		return errors.New("repair directory changed during rollback approval")
	}
	f2, err := openRepair(i2, p.Path, contentAction(p.Action), true)
	if err != nil {
		return err
	}
	s2, _, err := snapshot(f2, contentAction(p.Action))
	f2.Close()
	if err != nil {
		return err
	}
	if !r.After.matches(s2) {
		return errors.New("target changed during rollback approval")
	}
	s, _, err = snapshot(f, contentAction(p.Action))
	if err != nil {
		return err
	}
	if !r.After.matches(s) {
		return errors.New("open target changed during rollback approval")
	}
	r.Status = "rolling-back"
	if err = a.record(r); err != nil {
		return err
	}
	if e.Content {
		err = writeContent(f, e.Data)
	}
	if err == nil {
		err = f.Chmod(e.Mode)
	}
	if err == nil {
		_, err = verifyEffect(f, e)
	}
	if err != nil {
		r.Status = "recovery-required"
		r.Detail = "rollback failed: " + err.Error()
		_ = a.record(r)
		return fmt.Errorf("rollback failed; private backup retained: %w", err)
	}
	r.Status = "rolled-back"
	if err = a.record(r); err != nil {
		return err
	}
	fmt.Println("Original file bytes/mode restored and verified.")
	return nil
}
