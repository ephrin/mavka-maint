package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const repairLimit = 1024 * 1024

var repairID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var errDenied = errors.New("repair denied; target unchanged")

type fileState struct {
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
	UID    uint32 `json:"uid"`
	GID    uint32 `json:"gid"`
	Mode   uint32 `json:"mode"`
	Size   int64  `json:"size"`
	MTime  int64  `json:"mtime_ns"`
	Hash   string `json:"sha256,omitempty"`
}

type repairPlan struct {
	Version   int          `json:"version"`
	ID        string       `json:"id"`
	Created   time.Time    `json:"created"`
	Action    string       `json:"action"`
	Scope     string       `json:"scope"`
	Directory fileState    `json:"directory"`
	Path      string       `json:"path"`
	Before    fileState    `json:"before"`
	Service   *servicePlan `json:"service,omitempty"`
}

type repairRecord struct {
	Plan         repairPlan    `json:"plan"`
	Status       string        `json:"status"`
	After        fileState     `json:"after"`
	Updated      time.Time     `json:"updated"`
	Detail       string        `json:"detail,omitempty"`
	ServiceAfter *serviceState `json:"service_after,omitempty"`
}

type repairEffect struct {
	Data    []byte
	Mode    os.FileMode
	Summary string
	Content bool
	Hash    string
}
type repairApproval func(context.Context, string, string) error

func stateOf(info os.FileInfo) (fileState, error) {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileState{}, errors.New("file identity unavailable")
	}
	return fileState{Device: uint64(s.Dev), Inode: uint64(s.Ino), UID: s.Uid, GID: s.Gid, Mode: uint32(info.Mode().Perm()), Size: info.Size(), MTime: info.ModTime().UnixNano()}, nil
}

func (s fileState) matches(t fileState) bool {
	return s.Device == t.Device && s.Inode == t.Inode && s.UID == t.UID && s.GID == t.GID && s.Mode == t.Mode && s.Size == t.Size && s.MTime == t.MTime && (s.Hash == "" || s.Hash == t.Hash)
}
func (s fileState) sameIdentity(t fileState) bool {
	return s.Device == t.Device && s.Inode == t.Inode && s.UID == t.UID
}
func hashBytes(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func repairName(path string) error {
	if path == "" || path == "." || filepath.Base(path) != path || strings.TrimSpace(path) != path || len(path) > 200 || deniedName(path) {
		return errors.New("repair target must be a non-secret filename directly inside --scope; select its containing directory")
	}
	for _, r := range path {
		if !(unicode.IsLetter(r) || unicode.IsNumber(r) || strings.ContainsRune("._- ", r)) {
			return errors.New("repair filename contains unsupported characters")
		}
	}
	return nil
}

func contentAction(action string) bool { return action == "json-bom" || action == "normalize-crlf" }
func knownAction(action string) bool {
	return contentAction(action) || action == "private-mode" || action == "owner-write" || action == "service-restart"
}

func inspectRepairScope(scope string) (*Inspector, fileState, error) {
	i, err := newInspector(scope)
	if err != nil {
		return nil, fileState{}, err
	}
	if i.root == nil {
		return nil, fileState{}, errors.New("repairs need an explicit --scope directory")
	}
	info, err := i.root.Stat(".")
	if err != nil {
		i.close()
		return nil, fileState{}, err
	}
	s, err := stateOf(info)
	if err != nil {
		i.close()
		return nil, s, err
	}
	if s.UID != uint32(os.Getuid()) || info.Mode().Perm()&0022 != 0 {
		i.close()
		return nil, s, errors.New("repair scope must be owned by you and not writable by group/others")
	}
	return i, s, nil
}

func openRepair(i *Inspector, path string, content, write bool) (*os.File, error) {
	if err := repairName(path); err != nil {
		return nil, err
	}
	flag := os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	if content && write {
		flag = os.O_RDWR | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	}
	f, err := openRepairLeaf(i.root, path, flag)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Nlink != 1 || st.Uid != uint32(os.Getuid()) || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || info.Size() > repairLimit {
		f.Close()
		return nil, errors.New("repair requires your own regular, single-link file <=1 MiB without special permission bits")
	}
	return f, nil
}

// os.Root follows in-root symlinks even when O_NOFOLLOW is passed. Check a
// direct leaf on both sides of the open and bind the descriptor to that inode.
// Root itself prevents escaping the directory; no bytes are read before checks.
func openRepairLeaf(root *os.Root, name string, flags int) (*os.File, error) {
	if filepath.Base(name) != name {
		return nil, errors.New("expected a direct filename")
	}
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("symlinks and special files are excluded")
	}
	f, err := root.OpenFile(name, flags, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	after, err := root.Lstat(name)
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, opened) || !os.SameFile(opened, after) {
		f.Close()
		return nil, errors.New("file identity changed while opening")
	}
	return f, nil
}

func snapshot(f *os.File, needContent bool) (fileState, []byte, error) {
	info, err := f.Stat()
	if err != nil {
		return fileState{}, nil, err
	}
	s, err := stateOf(info)
	if err != nil {
		return s, nil, err
	}
	_, seekErr := f.Seek(0, io.SeekStart)
	var b []byte
	if seekErr == nil {
		b, err = io.ReadAll(io.LimitReader(f, repairLimit+1))
	} else {
		err = seekErr
	}
	if err != nil {
		return s, nil, err
	}
	if len(b) > repairLimit {
		return s, nil, errors.New("file grew past the repair limit")
	}
	after, err := f.Stat()
	if err != nil {
		return s, nil, err
	}
	a, err := stateOf(after)
	if err != nil {
		return s, nil, err
	}
	if !s.matches(a) {
		return s, nil, errors.New("file changed while being inspected")
	}
	s.Hash = hashBytes(b)
	return s, b, nil
}

func deriveEffect(action, path string, s fileState, b []byte) (repairEffect, error) {
	e := repairEffect{Mode: os.FileMode(s.Mode), Data: b, Content: contentAction(action), Hash: s.Hash}
	switch action {
	case "private-mode":
		e.Mode = (e.Mode & 0700) | 0600
		e.Summary = "Set owner read/write, preserve owner execute, and remove all group/other POSIX permissions. ACL grants are not changed."
	case "owner-write":
		e.Mode |= 0200
		e.Summary = "Restore owner write permission on a readable file; preserve all other existing POSIX permissions."
	case "json-bom":
		if strings.ToLower(filepath.Ext(path)) != ".json" || !bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}) {
			return e, errors.New("json-bom requires a .json file beginning with a UTF-8 BOM")
		}
		e.Data = bytes.Clone(b[3:])
		if !json.Valid(e.Data) {
			return e, errors.New("removing the BOM would not produce valid JSON")
		}
		e.Summary = "Remove exactly the three-byte UTF-8 BOM; validate the remaining JSON. No setting values are edited."
	case "normalize-crlf":
		ext := strings.ToLower(filepath.Ext(path))
		allowed := map[string]bool{".json": true, ".conf": true, ".ini": true, ".txt": true, ".yaml": true, ".yml": true, ".sh": true}
		if !allowed[ext] {
			return e, errors.New("line-ending repair supports .json/.conf/.ini/.txt/.yaml/.yml/.sh files only")
		}
		e.Data = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
		e.Summary = fmt.Sprintf("Convert %d CRLF line endings to LF. All other bytes remain unchanged; scripts are not executed.", bytes.Count(b, []byte("\r\n")))
		if ext == ".json" && !json.Valid(e.Data) {
			return e, errors.New("line-ending repair would not produce valid JSON")
		}
	default:
		return e, errors.New("unsupported repair recipe; arbitrary commands, replacement content and privileged operations are unavailable")
	}
	if e.Content && (!utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0) {
		return e, errors.New("content repair requires UTF-8 text without NUL bytes")
	}
	if e.Mode == os.FileMode(s.Mode) && (!e.Content || bytes.Equal(e.Data, b)) {
		return e, errors.New("target already satisfies this recipe; no change needed")
	}
	return e, nil
}

func (a *App) repairDir(kind string) string { return filepath.Join(a.State, "repairs", kind) }
func ensurePrivate(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	i, err := os.Lstat(path)
	if err != nil {
		return err
	}
	s, err := stateOf(i)
	if err != nil {
		return err
	}
	if !i.IsDir() || i.Mode()&os.ModeSymlink != 0 || i.Mode().Perm() != 0700 || s.UID != uint32(os.Getuid()) {
		return fmt.Errorf("repair storage must be your own private directory: %s", path)
	}
	return nil
}
func (a *App) repairStorage() error {
	for _, p := range []string{a.State, filepath.Join(a.State, "repairs"), a.repairDir("plans"), a.repairDir("records"), a.repairDir("backups")} {
		if err := ensurePrivate(p); err != nil {
			return err
		}
	}
	return nil
}

func strictJSON(b []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	var tail any
	if err := d.Decode(&tail); err != io.EOF {
		return errors.New("expected exactly one JSON object")
	}
	return nil
}

func saveExclusive(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err != nil {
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
	return syncDirectory(filepath.Dir(path))
}

func (a *App) proposeRepair(scope, action, path string) (repairPlan, repairEffect, error) {
	var p repairPlan
	var effect repairEffect
	if !knownAction(action) || action == "service-restart" {
		return p, effect, errors.New("unsupported repair recipe")
	}
	i, dir, err := inspectRepairScope(scope)
	if err != nil {
		return p, effect, err
	}
	defer i.close()
	f, err := openRepair(i, path, contentAction(action), false)
	if err != nil {
		return p, effect, err
	}
	defer f.Close()
	before, data, err := snapshot(f, contentAction(action))
	if err != nil {
		return p, effect, err
	}
	effect, err = deriveEffect(action, path, before, data)
	if err != nil {
		return p, effect, err
	}
	p = repairPlan{Version: 1, Created: time.Now().UTC(), Action: action, Scope: i.scope, Directory: dir, Path: path, Before: before}
	err = a.savePlan(&p)
	return p, effect, err
}

func (a *App) savePlan(p *repairPlan) error {
	if err := a.repairStorage(); err != nil {
		return err
	}
	entries, err := os.ReadDir(a.repairDir("plans"))
	if err != nil {
		return err
	}
	pending := 0
	for _, entry := range entries {
		if _, e := os.Lstat(filepath.Join(a.repairDir("records"), entry.Name())); os.IsNotExist(e) {
			pending++
		} else if e != nil {
			return e
		}
	}
	if pending >= 100 {
		return errors.New("repair plan limit reached (100); review and remove old plans with repair forget")
	}
	random := make([]byte, 16)
	if _, err = rand.Read(random); err != nil {
		return err
	}
	p.ID = hex.EncodeToString(random)
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return saveExclusive(filepath.Join(a.repairDir("plans"), p.ID+".json"), append(b, '\n'))
}

func (a *App) readRepairJSON(kind, id string, out any) error {
	if !repairID.MatchString(id) {
		return errors.New("invalid repair ID")
	}
	root, err := os.OpenRoot(a.repairDir(kind))
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := openRepairLeaf(root, id+".json", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Nlink != 1 || info.Mode().Perm() != 0600 || st.Uid != uint32(os.Getuid()) || info.Size() > 32768 {
		return errors.New("invalid repair record permissions/type/size")
	}
	b, err := io.ReadAll(io.LimitReader(f, 32769))
	if err != nil {
		return err
	}
	if len(b) > 32768 {
		return errors.New("repair record too large")
	}
	return strictJSON(b, out)
}

func (a *App) loadPlan(id string) (repairPlan, error) {
	var p repairPlan
	if err := a.readRepairJSON("plans", id, &p); err != nil {
		return p, err
	}
	if p.Version != 1 || p.ID != id || !knownAction(p.Action) || !filepath.IsAbs(p.Scope) || p.Before.UID != uint32(os.Getuid()) || p.Before.Mode & ^uint32(0777) != 0 || p.Before.Size < 0 || p.Before.Size > repairLimit || len(p.Before.Hash) != 64 {
		return p, errors.New("invalid repair plan")
	}
	if err := repairName(p.Path); err != nil {
		return p, err
	}
	if (p.Action == "service-restart") != (p.Service != nil) {
		return p, errors.New("invalid service plan")
	}
	if p.Service != nil {
		if err := validateServicePlan(p); err != nil {
			return p, err
		}
	}
	return p, nil
}

func planDigest(p repairPlan) string { b, _ := json.Marshal(p); return hashBytes(b)[:16] }
func previewRepair(p repairPlan, e repairEffect) string {
	if p.Service != nil {
		return previewService(p, nil, false)
	}
	text := fmt.Sprintf("MAVKA EXECUTOR REVIEW\nPlan: %s\nFingerprint: %s\nRecipe: %s\nTarget: %q\nEffect: %s\nPOSIX mode: %04o -> %04o\n", p.ID, planDigest(p), p.Action, filepath.Join(p.Scope, p.Path), e.Summary, p.Before.Mode, e.Mode)
	if e.Content {
		text += fmt.Sprintf("Bytes: %d -> %d\nSHA-256 before: %s\nSHA-256 after:  %s\n", p.Before.Size, len(e.Data), p.Before.Hash, hashBytes(e.Data))
	}
	text += "Verification: exact resulting bytes (for content repairs) and POSIX mode; application health is not inferred.\nBackup: private original bytes for content repairs; original mode/identity for permission repairs.\nRollback: mavka-maint repair rollback " + p.ID + " (refuses if the target changed afterward).\nNo change has been applied by this preview.\n"
	return text
}

func (a *App) checkedTarget(p repairPlan, write bool) (*Inspector, *os.File, []byte, repairEffect, error) {
	var e repairEffect
	if p.Service != nil || p.Action == "service-restart" {
		return nil, nil, nil, e, errors.New("service plans require the service executor")
	}
	i, dir, err := inspectRepairScope(p.Scope)
	if err != nil {
		return nil, nil, nil, e, err
	}
	if !p.Directory.sameIdentity(dir) {
		i.close()
		return nil, nil, nil, e, errors.New("scope directory identity changed; create a new plan")
	}
	f, err := openRepair(i, p.Path, contentAction(p.Action), write)
	if err != nil {
		i.close()
		return nil, nil, nil, e, err
	}
	s, b, err := snapshot(f, contentAction(p.Action))
	if err == nil && !p.Before.matches(s) {
		err = errors.New("target changed since the plan was created; create a new plan")
	}
	if err == nil {
		e, err = deriveEffect(p.Action, p.Path, s, b)
	}
	if err != nil {
		f.Close()
		i.close()
		return nil, nil, nil, e, err
	}
	return i, f, b, e, nil
}

func (a *App) record(r repairRecord) error {
	r.Updated = time.Now().UTC()
	return writeJSON(filepath.Join(a.repairDir("records"), r.Plan.ID+".json"), r)
}

func writeContent(f *os.File, data []byte) error {
	if _, err := f.WriteAt(data, 0); err != nil {
		return err
	}
	if err := f.Truncate(int64(len(data))); err != nil {
		return err
	}
	return f.Sync()
}

func verifyEffect(f *os.File, e repairEffect) (fileState, error) {
	s, b, err := snapshot(f, e.Content)
	if err != nil {
		return s, err
	}
	if s.Mode != uint32(e.Mode.Perm()) {
		return s, errors.New("permission verification failed")
	}
	if e.Content && !bytes.Equal(e.Data, b) {
		return s, errors.New("content verification failed")
	}
	if !e.Content && e.Hash != "" && s.Hash != e.Hash {
		return s, errors.New("file content changed during permission repair")
	}
	return s, nil
}

func (a *App) applyRepair(ctx context.Context, id string, approve repairApproval) error {
	return a.applyRepairUsing(ctx, id, approve, func(f *os.File, e repairEffect) error {
		if e.Content {
			return writeContent(f, e.Data)
		}
		return f.Chmod(e.Mode)
	})
}

// The operation parameter lets fixture tests inject an I/O failure after a
// partial write, exercising recovery without damaging a real filesystem.
func (a *App) applyRepairUsing(ctx context.Context, id string, approve repairApproval, operation func(*os.File, repairEffect) error) error {
	if err := a.executorOnly(); err != nil {
		return err
	}
	if err := a.repairStorage(); err != nil {
		return err
	}
	lock, err := acquire(filepath.Join(a.State, "session.lock"))
	if err != nil {
		return errors.New("exit the Mavka chat before approving a repair")
	}
	defer release(lock)
	lock2, err := acquire(filepath.Join(a.State, "repair.lock"))
	if err != nil {
		return err
	}
	defer release(lock2)
	p, err := a.loadPlan(id)
	if err != nil {
		return err
	}
	if time.Since(p.Created) > 30*time.Minute || p.Created.After(time.Now().Add(time.Minute)) {
		return errors.New("repair plan expired; create a fresh plan")
	}
	if _, err = os.Lstat(filepath.Join(a.repairDir("records"), id+".json")); !os.IsNotExist(err) {
		return errors.New("this plan was already attempted; review its record and create a fresh plan")
	}
	i, f, b, e, err := a.checkedTarget(p, true)
	if err != nil {
		return err
	}
	defer i.close()
	defer f.Close()
	if approve == nil {
		return errDenied
	}
	if err = approve(ctx, previewRepair(p, e), "apply "+id+" "+planDigest(p)); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// Approval authorizes this exact in-memory plan. Reopen and compare again to
	// reject replacement, changed contents or changed permissions during review.
	i2, f2, _, _, err := a.checkedTarget(p, true)
	if err != nil {
		return err
	}
	i2.close()
	f2.Close()
	current, _, err := snapshot(f, contentAction(p.Action))
	if err != nil {
		return err
	}
	if !p.Before.matches(current) {
		return errors.New("open target changed during approval")
	}
	if e.Content {
		if err = saveExclusive(filepath.Join(a.repairDir("backups"), id+".bin"), b); err != nil {
			return err
		}
	}
	r := repairRecord{Plan: p, Status: "applying"}
	if err = a.record(r); err != nil {
		return err
	}
	err = operation(f, e)
	if err == nil {
		r.After, err = verifyEffect(f, e)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		r.Detail = err.Error()
		restoreErr := error(nil)
		if e.Content {
			restoreErr = writeContent(f, b)
		}
		if restoreErr == nil {
			restoreErr = f.Chmod(os.FileMode(p.Before.Mode))
		}
		if restoreErr == nil {
			_, restoreErr = verifyEffect(f, repairEffect{Content: e.Content, Data: b, Mode: os.FileMode(p.Before.Mode), Hash: p.Before.Hash})
		}
		if restoreErr != nil {
			r.Status = "recovery-required"
			r.Detail += "; restoration failed: " + restoreErr.Error()
		} else {
			r.Status = "failed-restored"
		}
		if recordErr := a.record(r); recordErr != nil {
			return fmt.Errorf("repair failed: %v; recovery status %s; recording failed: %w", err, r.Status, recordErr)
		}
		return fmt.Errorf("repair failed: %v; recovery status: %s", err, r.Status)
	}
	r.Status = "applied"
	if err = a.record(r); err != nil {
		return fmt.Errorf("repair verified but final record failed; backup retained: %w", err)
	}
	fmt.Println("Repair applied and verified. Rollback: mavka-maint repair rollback", id)
	return nil
}

func (a *App) executorOnly() error {
	if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() {
		return errors.New("do not run Mavka as root; privileged repair recipes are not enabled")
	}
	if os.Getenv("MAVKA_COMPONENT") == "model" {
		return errors.New("the model process cannot execute or approve repairs")
	}
	return nil
}
