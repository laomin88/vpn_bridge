#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root/core"
export CGO_ENABLED=1
case "${1:-}" in
 android)
    ndk=${ANDROID_NDK_HOME:-"${ANDROID_HOME:?Set ANDROID_HOME}/ndk/26.3.11579264"}
    case "$(uname -s)" in
        Darwin) host=darwin-x86_64 ;;
        Linux) host=linux-x86_64 ;;
    esac
    for arch in ${ANDROID_ARCHS:-arm64 amd64}; do
        case "$arch" in
            arm64) abi=arm64-v8a; triple=aarch64 ;;
            amd64) abi=x86_64; triple=x86_64 ;;
            *) echo "Unknown Android arch: $arch" >&2; exit 1 ;;
        esac
        dir="$root/android/app/src/main/jniLibs/$abi"
        mkdir -p "$dir"
        GOOS=android GOARCH="$arch" CC="$ndk/toolchains/llvm/prebuilt/$host/bin/$triple-linux-android28-clang" \
        go build -trimpath -ldflags="-s -w -extldflags=-Wl,-z,max-page-size=16384" -buildmode=c-shared -o "$dir/libharbor.so" ./mobile
        rm -f "$dir/libharbor.h"
    done
    ;;
 iphoneos|iphonesimulator)
    sdk=$1
    dir="$root/ios/Native/$sdk"
    mkdir -p "$dir"
    target=arm64-apple-ios16.0
    if [[ "$sdk" == iphonesimulator ]]; then target="$target-simulator"; fi
    flags="-isysroot $(xcrun --sdk "$sdk" --show-sdk-path) -target $target"
    GOOS=ios GOARCH=arm64 CC="$(xcrun --sdk "$sdk" -f clang)" CGO_CFLAGS="$flags" CGO_LDFLAGS="$flags" \
    go build -trimpath -ldflags="-s -w" -buildmode=c-archive -o "$dir/libharbor.a" ./mobile
    ;;
 *) echo "Usage: $0 android|iphoneos|iphonesimulator" >&2; exit 1 ;;
esac
