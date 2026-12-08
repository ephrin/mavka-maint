#!/bin/sh
set -eu
project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
exec python3 - "$project_dir/bin/mavka-maint.app" "${MAVKA_APP_DIR:-$HOME/Applications}" <<'PY'
import os, pathlib, plistlib, shutil, subprocess, sys, tempfile
source, folder = map(pathlib.Path,sys.argv[1:])
expected='local.mavka-maint.alerts'
def validate(app):
    if app.is_symlink() or not app.is_dir(): raise SystemExit('Refusing a symlink or non-app target: '+str(app))
    with (app/'Contents/Info.plist').open('rb') as f: info=plistlib.load(f)
    if info.get('CFBundleIdentifier') != expected or info.get('CFBundleExecutable') != 'mavka-maint-ui':
        raise SystemExit('Refusing to replace an unrelated application: '+str(app))
validate(source)
subprocess.run(['/usr/bin/codesign','--verify','--deep','--strict',str(source)],check=True)
folder.mkdir(parents=True,exist_ok=True)
if folder.is_symlink(): raise SystemExit('Choose a real installation directory, not a symlink.')
target=folder/'mavka-maint.app'
if target.exists() or target.is_symlink():
    validate(target)
    executable=str(target/'Contents/MacOS/mavka-maint-ui')
    processes=subprocess.check_output(['/bin/ps','-axo','comm='],text=True).splitlines()
    if executable in (line.strip() for line in processes): raise SystemExit('Quit mavka-maint before installing this update.')
with tempfile.TemporaryDirectory(prefix='.mavka-maint-install-',dir=folder) as staging:
    stage=pathlib.Path(staging)/'mavka-maint.app'
    subprocess.run(['/usr/bin/ditto',str(source),str(stage)],check=True)
    validate(stage)
    backup=pathlib.Path(staging)/'previous.app'
    if target.exists(): os.rename(target,backup)
    try: os.rename(stage,target)
    except BaseException:
        if backup.exists(): os.rename(backup,target)
        raise
print('Installed '+str(target))
print('Open the app, select a log folder, and enable notifications in its setup screen.')
PY
