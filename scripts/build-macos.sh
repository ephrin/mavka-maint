#!/bin/sh
set -eu
project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$project_dir"
app_path="$project_dir/bin/mavka-maint.app"
mkdir -p "$app_path/Contents/MacOS" "$app_path/Contents/Resources"
export GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off
go build -trimpath -o "$app_path/Contents/MacOS/mavka-maint" ./cmd/mavka-maint
machine_arch=$(uname -m)
xcrun swiftc -swift-version 5 -target "$machine_arch-apple-macosx13.0" -O \
  -framework AppKit -framework SwiftUI -framework UserNotifications -framework ServiceManagement \
  macos/RulesFile.swift macos/EventDetails.swift macos/AlertStore.swift macos/Views.swift macos/main.swift -o "$app_path/Contents/MacOS/mavka-maint-ui"
icon_work=$(mktemp -d "$project_dir/bin/.mavka-maint-icons.XXXXXX")
trap 'rm -rf "$icon_work"' EXIT HUP INT TERM
xcrun swiftc macos/Icon.swift -o "$icon_work/mavka-maint-icon"
"$icon_work/mavka-maint-icon" "$icon_work/Mavka.iconset"
/usr/bin/iconutil -c icns "$icon_work/Mavka.iconset" -o "$app_path/Contents/Resources/Mavka.icns"
cp macos/Info.plist "$app_path/Contents/Info.plist"
printf 'APPL????' > "$app_path/Contents/PkgInfo"
/usr/bin/codesign --force --sign - --identifier local.mavka-maint.backend "$app_path/Contents/MacOS/mavka-maint"
/usr/bin/codesign --force --sign - --identifier local.mavka-maint.alerts "$app_path"
/usr/bin/codesign --verify --deep --strict "$app_path"
printf 'Built %s\n' "$app_path"
