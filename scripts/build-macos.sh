#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
[[ $(uname -s) == Darwin ]] || { echo 'Run on macOS with Xcode Command Line Tools and Go installed.' >&2; exit 1; }
command -v go >/dev/null; xcrun --find swiftc >/dev/null
APP="$PWD/dist/ChaosLab.app"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp assets/ChaosLab.icns "$APP/Contents/Resources/ChaosLab.icns"
go build -trimpath -o "$APP/Contents/MacOS/chaoslab" ./cmd/chaoslab
xcrun swiftc -parse-as-library -O -target "$(uname -m)-apple-macos13.0" macos/ChaosLab.swift -o "$APP/Contents/MacOS/ChaosLab" -framework SwiftUI -framework WebKit -framework AppKit
cat > "$APP/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>CFBundleName</key><string>ChaosLab</string><key>CFBundleIdentifier</key><string>dev.chaoslab.local</string><key>CFBundleIconFile</key><string>ChaosLab.icns</string><key>CFBundleExecutable</key><string>ChaosLab</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleVersion</key><string>1</string><key>CFBundleShortVersionString</key><string>1.0.0</string><key>LSMinimumSystemVersion</key><string>13.0</string><key>NSHighResolutionCapable</key><true/><key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict></dict></plist>
PLIST
codesign --force --sign - "$APP/Contents/MacOS/chaoslab"
codesign --force --sign - "$APP"
codesign --verify --deep --strict "$APP"
echo "Built $APP"; open "$APP"
