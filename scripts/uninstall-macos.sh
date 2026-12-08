#!/bin/sh
set -eu
exec python3 - "${MAVKA_APP_DIR:-$HOME/Applications}/mavka-maint.app" <<'PY'
import pathlib, plistlib, shutil, subprocess, sys
app=pathlib.Path(sys.argv[1])
if not app.exists() and not app.is_symlink(): print('mavka-maint app is not installed.');raise SystemExit(0)
if app.is_symlink() or not app.is_dir(): raise SystemExit('Refusing to remove an unrelated target.')
with (app/'Contents/Info.plist').open('rb') as f: info=plistlib.load(f)
if info.get('CFBundleIdentifier')!='local.mavka-maint.alerts' or info.get('CFBundleExecutable')!='mavka-maint-ui': raise SystemExit('Refusing to remove an unrelated application.')
executable=str(app/'Contents/MacOS/mavka-maint-ui')
if executable in (line.strip() for line in subprocess.check_output(['/bin/ps','-axo','comm='],text=True).splitlines()): raise SystemExit('Quit mavka-maint from its menu bar before uninstalling.')
subprocess.run([executable,'--unregister-login'],check=True)
shutil.rmtree(app)
print('Removed '+str(app))
print('Private settings retained at ~/Library/Application Support/mavka-maint. CLI, runtime and model files were not removed.')
PY
