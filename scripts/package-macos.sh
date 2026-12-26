#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
root="$PWD"
build="$root/.build/mac"
app="$build/Harbor.app"
mkdir -p "$app/Contents/"{Resources,MacOS,Helpers} "$build"/{x86_64,arm64} dist
sdk=$(xcrun --sdk macosx --show-sdk-path)
helper="$app/Contents/Helpers/HarborTunnel"
xcrun clang -fobjc-arc -O2 -Wall -Wextra -Werror -framework Foundation -framework SystemConfiguration \
    -mmacosx-version-min=13.0 -arch arm64 -arch x86_64 macos/HarborTunnel.m -o "$helper"
codesign --force --sign "${HARBOR_MAC_SIGN:--}" "$helper"
digest=$(shasum -a 256 "$helper" | cut -d ' ' -f 1)
for arch in arm64 x86_64; do
 target="$arch-apple-macosx13.0"
 goarch=$arch
 if [ "$arch" = x86_64 ]; then goarch=amd64; fi
 dir="$build/$arch"
 flags="-isysroot $sdk -target $target"
 (cd core; CGO_ENABLED=1 GOOS=darwin GOARCH=$goarch CC="$(xcrun -f clang)" CGO_CFLAGS="$flags" CGO_LDFLAGS="$flags" go build -trimpath -ldflags="-s -w -X piranha.helperSHA=$digest" -buildmode=c-archive -o "$dir/libharbor.a" ./mobile)
 if [ "${1:-}" = core ]; then continue; fi
 xcrun swiftc -swift-version 5 -O -sdk "$sdk" -target "$target" -import-objc-header macos/Bridge.h macos/*.swift ios/Shared/RuleStorage.swift ios/Harbor/{Scanner,Engine,DeviceCountBadge,ProxyPolicy}.swift -L "$dir" -lharbor -framework Security -framework SystemConfiguration -lresolv -o "$dir/Harbor"
done
if [ "${1:-}" = core ]; then exit 0; fi
lipo -create "$build"/{arm64,x86_64}/Harbor -output "$app/Contents/MacOS/Harbor"
cp macos/Info.plist "$app/Contents/"
cp ios/Harbor/coast.png THIRD_PARTY_NOTICES.txt "$app/Contents/Resources/"
mkdir -p "$build/Harbor.iconset"
for size in 16 32 128 256 512; do
 for scale in 1 2; do
  extra=""
  if [ "$scale" -eq 2 ]; then extra="@2x"; fi
  sips -Z "$((size*scale))" ios/Harbor/Assets.xcassets/AppIcon.appiconset/Icon.png --out "$build/Harbor.iconset/icon_${size}x${size}$extra.png" >/dev/null
 done
done
iconutil --convert icns "$build/Harbor.iconset" --output "$app/Contents/Resources/Harbor.icns"
codesign --force --sign "${HARBOR_MAC_SIGN:--}" "$app"
codesign --verify --deep --strict "$app"
ditto -c -k --keepParent "$app" "$root/dist/Harbor-macOS.zip"
