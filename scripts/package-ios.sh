#!/usr/bin/env bash
# Make a standalone Xcode project for users who don't have Go installed.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
mkdir -p dist .build
stage=$(mktemp -d "$root/.build/ios-package.XXXXXX")
export COPYFILE_DISABLE=1
dir="$stage/Harbor-iOS"
mkdir -p "$dir"
./scripts/native.sh iphoneos
./scripts/native.sh iphonesimulator
cp -R ios/Harbor ios/Tunnel ios/Shared ios/*.plist ios/*.entitlements ios/Native THIRD_PARTY_NOTICES.txt "$dir/"
cp docs/安装到iPhone.md "$dir/README.md"
sed '/^    preBuildScripts:/,/^    settings:/{ /^    settings:/!d; }' ios/project.yml >"$dir/project.yml"
cd "$dir"
xcodegen generate
cd "$stage"
zip -qr Harbor-iOS.zip Harbor-iOS -x '*/.DS_Store' '*/xcuserdata/*'
mv Harbor-iOS.zip "$root/dist/Harbor-iOS.zip"
