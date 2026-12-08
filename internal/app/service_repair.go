package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type servicePolicy struct{ stable, interval, stopTimeout time.Duration }

var liveServicePolicy = servicePolicy{5 * time.Second, 250 * time.Millisecond, 10 * time.Second}

type checkedService struct {
	Spec              serviceSpec
	Data              []byte
	Directory, File   fileState
	Scope, Executable string
	ExecutableState   fileState
	State             serviceState
}

func validateServicePlan(p repairPlan) error {
	s := p.Service
	if p.Action != "service-restart" || s == nil || !validServiceLabel(s.Label) || !filepath.IsAbs(s.Executable) || len(s.ExecutableState.Hash) != 64 || len(s.Before.Configuration) != 64 || !failedService(s.Before) {
		return errors.New("invalid failed-service plan")
	}
	return nil
}
func failedService(s serviceState) bool {
	return s.State == "not running" && s.PID == 0 && s.Runs > 0 && s.ExitKnown && s.Exit != 0 && (s.Override == "default" || s.Override == "enabled")
}

func inspectService(ctx context.Context, ctl serviceController, scope, label, path string) (checkedService, error) {
	var c checkedService
	if !validServiceLabel(label) {
		return c, errors.New("select one non-Apple user service with --service LABEL; system domains and paths are not labels")
	}
	if filepath.Ext(path) != ".plist" {
		return c, errors.New("service repair needs its exact .plist file inside --scope")
	}
	i, dir, err := inspectRepairScope(scope)
	if err != nil {
		return c, err
	}
	defer i.close()
	f, err := openRepair(i, path, false, false)
	if err != nil {
		return c, err
	}
	defer f.Close()
	c.File, c.Data, err = snapshot(f, true)
	if err != nil {
		return c, err
	}
	if c.File.Mode&0022 != 0 {
		return c, errors.New("service plist must not be writable by group or others")
	}
	c.Spec, err = parseServicePlist(c.Data, label)
	if err != nil {
		return c, err
	}
	c.Scope = i.scope
	c.Directory = dir
	if !plainServiceValue(filepath.Join(c.Scope, path)) {
		return c, errors.New("unsupported service plist path")
	}
	c.Executable, c.ExecutableState, err = executableSnapshot(c.Spec.Program)
	if err != nil {
		return c, err
	}
	c.State, err = ctl.observe(ctx, c.Spec, filepath.Join(c.Scope, path))
	return c, err
}

func (a *App) proposeService(ctx context.Context, scope, label, path string, ctl serviceController) (repairPlan, error) {
	var p repairPlan
	c, err := inspectService(ctx, ctl, scope, label, path)
	if err != nil {
		return p, err
	}
	if !failedService(c.State) {
		return p, errors.New("restart supports only a loaded, enabled, stopped user service with a recorded nonzero exit; running, idle and automatic services are refused")
	}
	p = repairPlan{Version: 1, Created: time.Now().UTC(), Action: "service-restart", Scope: c.Scope, Directory: c.Directory, Path: path, Before: c.File, Service: &servicePlan{Label: label, Before: c.State, Executable: c.Executable, ExecutableState: c.ExecutableState}}
	err = a.savePlan(&p)
	return p, err
}

func (a *App) checkedService(ctx context.Context, p repairPlan, ctl serviceController) (checkedService, error) {
	var c checkedService
	if err := validateServicePlan(p); err != nil {
		return c, err
	}
	c, err := inspectService(ctx, ctl, p.Scope, p.Service.Label, p.Path)
	if err != nil {
		return c, err
	}
	if !p.Directory.sameIdentity(c.Directory) || !p.Before.matches(c.File) || c.Executable != p.Service.Executable || !p.Service.ExecutableState.matches(c.ExecutableState) || c.State.Configuration != p.Service.Before.Configuration {
		return c, errors.New("service definition, executable, enable state or loaded instance changed; refusing stale operation")
	}
	return c, nil
}

func previewService(p repairPlan, args []string, rollback bool) string {
	s := p.Service
	verb, effect := "RESTART", "Start this previously failed, stopped service once using its existing launchd configuration (kickstart -p; no forced kill)."
	if rollback {
		verb = "ROLLBACK"
		effect = "Send SIGTERM only to the verified restarted service and confirm it is loaded but stopped. No force-kill or configuration edits."
	}
	text := fmt.Sprintf("MAVKA EXECUTOR SERVICE %s REVIEW\nPlan: %s\nFingerprint: %s\nService: %q\nPlist: %q\nExecutable: %q\nExecutable SHA-256: %s\nEffect: %s\nBefore: loaded/stopped; prior exit %d; run count %d.\n", verb, p.ID, planDigest(p), serviceTarget(s.Label), filepath.Join(p.Scope, p.Path), s.Executable, s.ExecutableState.Hash, effect, s.Before.Exit, s.Before.Runs)
	if args != nil {
		text += fmt.Sprintf("Existing arguments (quoted, not shell input): %q\n", args)
	}
	text += "Verification: same loaded instance/configuration and new PID remains running for 5 seconds. This is process liveness, not application health.\nBackup: private original plist and lifecycle/executable fingerprints before starting. No plist, enable override or startup policy is edited.\nRollback limit: restores loaded/stopped lifecycle state only; cannot restore process memory, the original exit code, files, messages, network effects or other work performed by the service. The existing service runs with its normal launchd permissions, outside the model sandbox.\nIf startup verification fails or is cancelled, the executor attempts SIGTERM and verifies stopped state. A changed/replaced service or one that will not stop requires manual recovery; it is never force-killed.\n"
	if !rollback {
		text += "Rollback later: mavka-maint repair rollback " + p.ID + " (refuses changed service/definition).\nNo change has been applied by this preview.\n"
	}
	return text
}

func (a *App) serviceLocks() (func(), error) {
	if err := a.executorOnly(); err != nil {
		return nil, err
	}
	if err := a.repairStorage(); err != nil {
		return nil, err
	}
	l1, err := acquire(filepath.Join(a.State, "session.lock"))
	if err != nil {
		return nil, errors.New("exit the Mavka chat before service approval")
	}
	l2, err := acquire(filepath.Join(a.State, "repair.lock"))
	if err != nil {
		release(l1)
		return nil, err
	}
	return func() { release(l2); release(l1) }, nil
}
func serviceWait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func observeOwned(ctx context.Context, ctl serviceController, p repairPlan, spec serviceSpec, pid int, stoppedOK bool) (serviceState, error) {
	s, err := ctl.observe(ctx, spec, filepath.Join(p.Scope, p.Path))
	if err != nil {
		return s, err
	}
	if s.Configuration != p.Service.Before.Configuration || s.Runs != p.Service.Before.Runs+1 {
		return s, errors.New("service configuration/instance/run count changed; refusing another controller's service")
	}
	if stoppedOK && s.State == "not running" && s.PID == 0 {
		return s, nil
	}
	if s.State != "running" || s.PID != pid {
		return s, errors.New("restarted service is not running with the expected PID")
	}
	return s, nil
}

func verifyServiceRunning(ctx context.Context, ctl serviceController, p repairPlan, spec serviceSpec, pid int, policy servicePolicy) (serviceState, error) {
	ctx, cancel := context.WithTimeout(ctx, policy.stable+10*time.Second)
	defer cancel()
	start := time.Now()
	for {
		s, err := observeOwned(ctx, ctl, p, spec, pid, false)
		if err != nil {
			return s, err
		}
		if time.Since(start) >= policy.stable {
			return s, nil
		}
		if err = serviceWait(ctx, policy.interval); err != nil {
			return s, err
		}
	}
}

func (a *App) restoreService(ctx context.Context, ctl serviceController, p repairPlan, pid int, policy servicePolicy) error {
	c, err := a.checkedService(ctx, p, ctl)
	if err != nil {
		return err
	}
	if c.State.State == "not running" && c.State.PID == 0 && c.State.Runs == p.Service.Before.Runs+1 {
		return nil
	}
	if pid <= 0 {
		return errors.New("no confirmed restart PID/completed run; a launch request may still be pending, so manual recovery is required")
	}
	if _, err = observeOwned(ctx, ctl, p, c.Spec, pid, false); err != nil {
		return err
	}
	if err = ctl.stop(ctx, p.Service.Label); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, policy.stopTimeout)
	defer cancel()
	for {
		s, err := observeOwned(ctx, ctl, p, c.Spec, pid, true)
		if err != nil {
			return err
		}
		if s.State == "not running" {
			final, err := a.checkedService(ctx, p, ctl)
			if err != nil {
				return err
			}
			if final.State.State != "not running" || final.State.PID != 0 || final.State.Runs != s.Runs {
				return errors.New("service did not remain stopped")
			}
			return nil
		}
		if err = serviceWait(ctx, policy.interval); err != nil {
			return errors.New("service did not stop before the rollback deadline; no force-kill attempted")
		}
	}
}

func (a *App) applyService(ctx context.Context, id string, approve repairApproval, ctl serviceController, policy servicePolicy) error {
	unlock, err := a.serviceLocks()
	if err != nil {
		return err
	}
	defer unlock()
	p, err := a.loadPlan(id)
	if err != nil {
		return err
	}
	if err = validateServicePlan(p); err != nil {
		return err
	}
	if time.Since(p.Created) > 30*time.Minute || p.Created.After(time.Now().Add(time.Minute)) {
		return errors.New("service plan expired; create a fresh plan")
	}
	if _, err = os.Lstat(filepath.Join(a.repairDir("records"), id+".json")); !os.IsNotExist(err) {
		return errors.New("this plan was already attempted; review the record")
	}
	c, err := a.checkedService(ctx, p, ctl)
	if err != nil {
		return err
	}
	if c.State != p.Service.Before {
		return errors.New("service lifecycle changed since planning")
	}
	if approve == nil {
		return errDenied
	}
	if err = approve(ctx, previewService(p, c.Spec.Arguments, false), "apply "+id+" "+planDigest(p)); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if time.Since(p.Created) > 30*time.Minute {
		return errors.New("service plan expired during approval; create a fresh plan")
	}
	c, err = a.checkedService(ctx, p, ctl)
	if err != nil {
		return err
	}
	if c.State != p.Service.Before {
		return errors.New("service changed during approval")
	}
	if err = saveExclusive(filepath.Join(a.repairDir("backups"), id+".bin"), c.Data); err != nil {
		return err
	}
	r := repairRecord{Plan: p, Status: "applying", Detail: "Starting once; on failure restore loaded/stopped lifecycle state. External service effects are not reversible."}
	if err = a.record(r); err != nil {
		return err
	}
	pid, startErr := ctl.start(ctx, p.Service.Label)
	if startErr == nil {
		r.ServiceAfter = &serviceState{PID: pid, Runs: p.Service.Before.Runs + 1, Configuration: p.Service.Before.Configuration}
		startErr = a.record(r)
	}
	if startErr == nil {
		var observed serviceState
		observed, startErr = verifyServiceRunning(ctx, ctl, p, c.Spec, pid, policy)
		r.ServiceAfter = &observed
	}
	if startErr == nil {
		var final checkedService
		final, startErr = a.checkedService(ctx, p, ctl)
		if startErr == nil && (final.State.PID != pid || final.State.Runs != p.Service.Before.Runs+1 || final.State.State != "running") {
			startErr = errors.New("service changed before final verification")
		}
	}
	if startErr == nil {
		startErr = ctx.Err()
	}
	if startErr == nil {
		r.Status = "applied"
		r.Detail = "Verified stable process liveness; application health and external side effects are not verified."
		if err = a.record(r); err != nil {
			return fmt.Errorf("service started and verified but final journal failed; inspect backup/record manually: %w", err)
		}
		fmt.Println("Service started; stable PID verified. Rollback: mavka-maint repair rollback", id)
		return nil
	}
	// Recovery has its own bounded context so cancellation does not skip cleanup.
	recovery, cancel := context.WithTimeout(context.Background(), policy.stopTimeout+20*time.Second)
	defer cancel()
	restoreErr := a.restoreService(recovery, ctl, p, pid, policy)
	r.Status = "failed-restored"
	r.Detail = "Restart failed: " + startErr.Error() + "; prior loaded/stopped lifecycle state restored. Original exit code and external effects are not restored."
	if restoreErr != nil {
		r.Status = "recovery-required"
		r.Detail = "Restart failed: " + startErr.Error() + "; recovery failed: " + restoreErr.Error()
	}
	if err = a.record(r); err != nil {
		return fmt.Errorf("restart failed; status %s; recording failed: %w", r.Status, err)
	}
	return fmt.Errorf("restart failed: %v; recovery status: %s", startErr, r.Status)
}

func (a *App) rollbackService(ctx context.Context, id string, approve repairApproval, ctl serviceController, policy servicePolicy) error {
	unlock, err := a.serviceLocks()
	if err != nil {
		return err
	}
	defer unlock()
	var r repairRecord
	if err = a.readRepairJSON("records", id, &r); err != nil {
		return err
	}
	p := r.Plan
	if p.ID != id || p.Version != 1 || r.Status != "applied" || r.ServiceAfter == nil || validateServicePlan(p) != nil {
		return errors.New("only a verified service restart can be rolled back automatically")
	}
	backup, err := a.readBackup(id)
	if err != nil {
		return err
	}
	if hashBytes(backup) != p.Before.Hash {
		return errors.New("service backup checksum mismatch")
	}
	c, err := a.checkedService(ctx, p, ctl)
	if err != nil {
		return err
	}
	if c.State != *r.ServiceAfter {
		return errors.New("service changed after verification; refusing to stop a later instance")
	}
	if approve == nil {
		return errDenied
	}
	if err = approve(ctx, previewService(p, c.Spec.Arguments, true), "rollback "+id+" "+planDigest(p)); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	c, err = a.checkedService(ctx, p, ctl)
	if err != nil {
		return err
	}
	if c.State != *r.ServiceAfter {
		return errors.New("service changed during rollback approval")
	}
	r.Status = "rolling-back"
	if err = a.record(r); err != nil {
		return err
	}
	// Once approved and journaled, cancellation still permits completing the
	// bounded stop/verification rather than leaving an ambiguous half-operation.
	recovery, cancel := context.WithTimeout(context.Background(), policy.stopTimeout+20*time.Second)
	defer cancel()
	err = a.restoreService(recovery, ctl, p, r.ServiceAfter.PID, policy)
	if err != nil {
		r.Status = "recovery-required"
		r.Detail = "Service rollback failed: " + err.Error()
	} else {
		r.Status = "rolled-back"
		r.Detail = "Verified loaded/stopped with unchanged configuration. Original exit code, process memory and external effects are not restored."
	}
	if recordErr := a.record(r); recordErr != nil {
		return fmt.Errorf("rollback status %s; journal failed: %w", r.Status, recordErr)
	}
	if err != nil {
		return fmt.Errorf("service rollback failed; backup retained: %w", err)
	}
	fmt.Println("Service returned to loaded/stopped state; configuration unchanged. External application effects cannot be rolled back.")
	return nil
}

func selectedService(labels []string) string {
	if len(labels) == 1 {
		return strings.TrimSpace(labels[0])
	}
	return ""
}
