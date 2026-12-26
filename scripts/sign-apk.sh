#!/usr/bin/env bash
# A per-workspace key for sideload builds only. Back up .local-signing for upgrades.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ -n "${JAVA_HOME:-}" ]]; then export PATH="$JAVA_HOME/bin:$PATH"; fi
tools="${ANDROID_HOME:?Set ANDROID_HOME}/build-tools/35.0.0"
unsigned=android/app/build/outputs/apk/release/app-release-unsigned.apk
apk=dist/Harbor-Android.apk
test -f "$unsigned" || { echo 'Run ./gradlew assembleRelease in android/ first.' >&2; exit 1; }
mkdir -p dist
(
    umask 077
    mkdir -p .local-signing
    cd .local-signing
    if [[ ! -f harbor.p12 ]]; then
        openssl rand -hex 32 > password
        keytool -genkeypair -storetype PKCS12 -keystore harbor.p12 -storepass:file password \
            -alias harbor -keyalg RSA -keysize 3072 -validity 10000 -dname "CN=Harbor Local Build"
    fi
)
"$tools/zipalign" -c -P 16 4 "$unsigned"
"$tools/apksigner" sign --ks .local-signing/harbor.p12 --ks-pass file:.local-signing/password \
    --v4-signing-enabled false --out "$apk" "$unsigned"
"$tools/apksigner" verify --verbose "$apk"
