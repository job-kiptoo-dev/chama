#!/usr/bin/env bash
# Builds the signed release APK and installs it as public/chama.apk.
#
#   scripts/build-apk.sh
#
# Steps: preflight, tests, `fyne package`, post-build manifest patch
# (cmd/apkmanifest: targetSdkVersion 35, debuggable off), zipalign,
# apksigner (v1+v2+v3 with the release key), then verification of the
# result. Needs the key from scripts/create-release-keystore.sh.
#
# Overridable: ANDROID_HOME, ANDROID_NDK_HOME, FYNE, CHAMA_KEY_DIR.
# Never prints the keystore password.
set -euo pipefail

cd "$(dirname "$0")/.."

ANDROID_HOME="${ANDROID_HOME:-$HOME/Android/Sdk}"
ANDROID_NDK_HOME="${ANDROID_NDK_HOME:-$ANDROID_HOME/ndk/30.0.16248370}"
BT="$ANDROID_HOME/build-tools/35.0.0"
FYNE="${FYNE:-$HOME/go/bin/fyne}"
KEY_DIR="${CHAMA_KEY_DIR:-$HOME/.config/chama}"
KS="$KEY_DIR/release.keystore"
PASS="$KEY_DIR/release.keystore.pass"
ALIAS=chama
TARGET_SDK=35
MIN_SDK=21
APP_ID=ke.chama.treasurer
FYNE_WANT=v1.7.5
export ANDROID_HOME ANDROID_NDK_HOME

die() {
	echo "build-apk: $*" >&2
	exit 1
}
warn() { echo "build-apk: WARNING: $*" >&2; }
step() { echo "==> $*"; }

need_exec() { # name path
	[[ -x "$2" ]] || die "$1 not found at $2"
}

need_mode() { # path mode
	local got
	got=$(stat -c '%a' "$1")
	[[ "$got" == "$2" ]] || die "$1 has mode $got, want $2 (chmod $2 '$1')"
}

# ---- preflight --------------------------------------------------------------
step "Preflight"
need_exec fyne "$FYNE"
need_exec aapt "$BT/aapt"
need_exec zipalign "$BT/zipalign"
need_exec apksigner "$BT/apksigner"
KEYTOOL=$(command -v keytool) || die "keytool not found on PATH (install a JDK)"
[[ -d "$ANDROID_NDK_HOME" ]] || die "Android NDK not found at $ANDROID_NDK_HOME"
readelf_candidates=("$ANDROID_NDK_HOME"/toolchains/llvm/prebuilt/*/bin/llvm-readelf)
READELF="${readelf_candidates[0]}"
need_exec llvm-readelf "$READELF"
ANDROID_JAR="$ANDROID_HOME/platforms/android-$TARGET_SDK/android.jar"
[[ -f "$ANDROID_JAR" ]] || die "Android platform not found at $ANDROID_JAR"
command -v unzip >/dev/null 2>&1 || die "unzip not found on PATH"

[[ -f "$KS" ]] || die "release keystore not found at $KS (run scripts/create-release-keystore.sh once)"
[[ -f "$PASS" ]] || die "keystore password file not found at $PASS"
need_mode "$KEY_DIR" 700
need_mode "$KS" 600
need_mode "$PASS" 600

fyne_version=$("$FYNE" version 2>&1 || true)
if [[ "$fyne_version" != *"cli version: $FYNE_WANT"* ]]; then
	warn "fyne CLI is not $FYNE_WANT (got: ${fyne_version%%$'\n'*}); cmd/apkmanifest was written against $FYNE_WANT output"
fi

TOML=app/FyneApp.toml
VERSION=$(sed -n 's/^Version[[:space:]]*=[[:space:]]*"\([^"]*\)"[[:space:]]*$/\1/p' "$TOML")
BUILD=$(sed -n 's/^Build[[:space:]]*=[[:space:]]*\([0-9][0-9]*\)[[:space:]]*$/\1/p' "$TOML")
[[ -n "$VERSION" ]] || die "could not read Version from $TOML"
[[ -n "$BUILD" ]] || die "could not read Build from $TOML"
echo "Version $VERSION, build $BUILD"

keytool_listing=$("$KEYTOOL" -list -v -keystore "$KS" -alias "$ALIAS" -storepass:file "$PASS" 2>&1) ||
	die "keytool could not read $KS with alias $ALIAS"
CERT_SHA256=$(sed -n 's/^[[:space:]]*SHA256:[[:space:]]*//p' <<<"$keytool_listing" | head -n 1)
[[ -n "$CERT_SHA256" ]] || die "could not read the certificate SHA-256 from $KS"
CERT_HEX=$(tr -d ':' <<<"$CERT_SHA256" | tr 'A-F' 'a-f')

# ---- tests ------------------------------------------------------------------
step "Testing app module"
(
	cd app
	unformatted=$(gofmt -l .)
	[[ -z "$unformatted" ]] || die "gofmt needed in app/: $unformatted"
	go vet ./...
	go test ./...
)
step "Testing cmd/apkmanifest"
go test ./cmd/apkmanifest/...

# ---- build ------------------------------------------------------------------
WORK=$(mktemp -d)
cp "$TOML" "$WORK/FyneApp.toml.orig"
cleanup() {
	# fyne package bumps Build in FyneApp.toml; always put it back.
	cp "$WORK/FyneApp.toml.orig" "$TOML"
	rm -f app/Chama.apk
	rm -rf "$WORK"
}
trap cleanup EXIT

step "fyne package (android/arm64)"
# --release here only strips DWARF and trims paths; the manifest still says
# debuggable=true and targetSdkVersion 29 (fixed by the patch below).
(cd app && "$FYNE" package --os android/arm64 --release)
[[ -f app/Chama.apk ]] || die "fyne package did not produce app/Chama.apk"
mv app/Chama.apk "$WORK/fyne.apk"
cp "$WORK/FyneApp.toml.orig" "$TOML"

step "Patching AndroidManifest.xml"
go run ./cmd/apkmanifest -in "$WORK/fyne.apk" -out "$WORK/patched.apk" \
	-target-sdk "$TARGET_SDK" -min-sdk "$MIN_SDK"

step "zipalign"
"$BT/zipalign" -f -p 4 "$WORK/patched.apk" "$WORK/aligned.apk"
"$BT/zipalign" -c -p 4 "$WORK/aligned.apk" || die "zipalign check failed"

step "apksigner sign"
# No --key-pass: apksigner reads both passwords from one file line by line,
# so naming the same file twice fails with EOF. Without --key-pass it uses
# the keystore password for the key, which is what the keystore script set.
"$BT/apksigner" sign --ks "$KS" --ks-key-alias "$ALIAS" \
	--ks-pass "file:$PASS" \
	--v4-signing-enabled false \
	--out "$WORK/signed.apk" "$WORK/aligned.apk"

# ---- verify -----------------------------------------------------------------
step "Verifying"
SIGNED="$WORK/signed.apk"

badging=$("$BT/aapt" dump badging "$SIGNED") || die "aapt dump badging failed"
expect_line() { # description fixed-string
	grep -qF -- "$2" <<<"$badging" || die "badging: missing $1 ($2)"
}
expect_line "package name" "name='$APP_ID'"
expect_line "versionCode" "versionCode='$BUILD'"
expect_line "versionName" "versionName='$VERSION'"
expect_line "minSdkVersion" "sdkVersion:'$MIN_SDK'"
expect_line "targetSdkVersion" "targetSdkVersion:'$TARGET_SDK'"
expect_line "INTERNET permission" "uses-permission: name='android.permission.INTERNET'"
if grep -q '^application-debuggable' <<<"$badging"; then
	die "badging: APK is still debuggable"
fi

sig=$("$BT/apksigner" verify --verbose --print-certs "$SIGNED" 2>&1) || {
	printf '%s\n' "$sig" >&2
	die "apksigner verify failed"
}
grep -qF "Verified using v2 scheme (APK Signature Scheme v2): true" <<<"$sig" ||
	die "apksigner: APK Signature Scheme v2 not verified"
if grep -qi 'CN=gomobile' <<<"$sig"; then
	die "apksigner: APK is signed with the gomobile debug key"
fi
signer_hex=$(sed -n 's/^Signer #1 certificate SHA-256 digest:[[:space:]]*//p' <<<"$sig" | head -n 1 | tr -d ':' | tr 'A-F' 'a-f')
[[ "$signer_hex" == "$CERT_HEX" ]] ||
	die "apksigner: signer SHA-256 '$signer_hex' does not match keystore $CERT_HEX"

mkdir "$WORK/lib"
unzip -q "$SIGNED" 'lib/arm64-v8a/*.so' -d "$WORK/lib" || die "no lib/arm64-v8a/*.so in the APK"
so_count=0
for so in "$WORK"/lib/lib/arm64-v8a/*.so; do
	[[ -f "$so" ]] || continue
	so_count=$((so_count + 1))
	aligns=$("$READELF" -lW "$so" | awk '$1 == "LOAD" { print $NF }')
	[[ -n "$aligns" ]] || die "$(basename "$so"): no LOAD segments"
	while read -r a; do
		(($((a)) >= 0x4000)) || die "$(basename "$so"): LOAD segment aligned to $a, want >= 0x4000 (16 KB pages)"
	done <<<"$aligns"
	echo "$(basename "$so"): LOAD alignments $(tr '\n' ' ' <<<"$aligns")(all >= 0x4000)"
done
((so_count > 0)) || die "no native libraries found in lib/arm64-v8a/"

# ---- install ----------------------------------------------------------------
cp "$SIGNED" public/chama.apk
APK_SHA256=$(sha256sum public/chama.apk | cut -d ' ' -f 1)

echo
grep -F -- "name='$APP_ID'" <<<"$badging"
grep -E "^(sdkVersion|targetSdkVersion):" <<<"$badging"
grep -E "^Verified using" <<<"$sig"
echo
echo "public/chama.apk"
echo "  version:      $VERSION (build $BUILD)"
echo "  sha256:       $APK_SHA256"
echo "  cert SHA-256: $CERT_SHA256"
if ! grep -qF -- "$APK_SHA256" public/index.html; then
	warn "public/index.html does not contain the new sha256; update the Verify section"
fi
