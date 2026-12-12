#!/usr/bin/env bash
# Creates the Chama release signing key, once. Never overwrites an existing
# key: losing or replacing it means users must uninstall to upgrade.
#
#   scripts/create-release-keystore.sh
#
# CHAMA_KEY_DIR overrides the key directory (default ~/.config/chama).
# Prints only paths and the certificate fingerprint, never the password.
set -euo pipefail

KEY_DIR="${CHAMA_KEY_DIR:-$HOME/.config/chama}"
KS="$KEY_DIR/release.keystore"
PASS="$KEY_DIR/release.keystore.pass"
ALIAS=chama

die() {
	echo "create-release-keystore: $*" >&2
	exit 1
}

command -v keytool >/dev/null 2>&1 || die "keytool not found (install a JDK)"

umask 077
mkdir -p "$KEY_DIR"
chmod 700 "$KEY_DIR"

for f in "$KS" "$PASS"; do
	if [[ -e "$f" ]]; then
		die "refusing to overwrite existing $f"
	fi
done

cleanup_failed() {
	rm -f "$KS" "$PASS"
}

if ! head -c 48 /dev/urandom | base64 | tr -d '\n/+=' >"$PASS"; then
	cleanup_failed
	die "could not generate a password"
fi
chmod 600 "$PASS"
if (($(wc -c <"$PASS") < 32)); then
	cleanup_failed
	die "generated password is too short"
fi

# keytool output is shown only on failure; it never contains the password.
if ! gen_out=$(keytool -genkeypair \
	-keystore "$KS" -storetype PKCS12 -alias "$ALIAS" \
	-keyalg RSA -keysize 4096 -validity 10000 \
	-dname "CN=Chama Treasurer, O=Chama, C=KE" \
	-storepass:file "$PASS" -keypass:file "$PASS" -noprompt 2>&1); then
	cleanup_failed
	printf '%s\n' "$gen_out" >&2
	die "keytool -genkeypair failed"
fi
chmod 600 "$KS"

if ! listing=$(keytool -list -v -keystore "$KS" -alias "$ALIAS" -storepass:file "$PASS" 2>/dev/null); then
	die "keytool -list failed for $KS"
fi
cert_sha256=$(printf '%s\n' "$listing" | sed -n 's/^[[:space:]]*SHA256:[[:space:]]*//p' | head -n 1)
if [[ -z "$cert_sha256" ]]; then
	die "could not read the certificate SHA-256 from $KS"
fi

echo "Keystore:        $KS"
echo "Password file:   $PASS"
echo "Key alias:       $ALIAS"
echo "Cert SHA-256:    $cert_sha256"
echo
echo "WARNING: back up BOTH files offline now (e.g. an encrypted USB stick)."
echo "Without them no future update can be signed; users would have to"
echo "uninstall and reinstall. Never commit them."
