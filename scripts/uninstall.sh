#!/bin/sh
set -eu
install_dir=${MAVKA_BIN_DIR:-"$HOME/.local/bin"}
binary="$install_dir/mavka-maint"
if [ ! -f "$binary" ]; then printf 'Mavka executable is not installed.\n'; exit 0; fi
if [ -L "$binary" ] || ! "$binary" --version 2>/dev/null | /usr/bin/grep -q '^mavka-maint '; then
  printf 'Refusing to remove an unrelated executable: %s\n' "$binary" >&2; exit 1
fi
"$binary" stop
rm -- "$binary"
printf 'Removed %s. Retained local config/cache for recovery; see docs/OFFLINE.md.\n' "$binary"
