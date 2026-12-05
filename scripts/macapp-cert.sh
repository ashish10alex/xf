#!/bin/sh
# Makes the "xf local" code-signing certificate in the login keychain, so
# the Mac app (xf app install) keeps its privacy grants, such as access to
# Documents, across new builds of xf. Without it the app's copy of xf is
# signed ad hoc, by its hash, and macOS asks again after each build. With
# it, xf signs that copy with the certificate whenever it takes a new xf
# (internal/macapp/bundle.go, sign).
#
#   scripts/macapp-cert.sh
#
# Run it once per Mac, from a terminal: macOS asks for your password, to
# trust the certificate for code signing. Run again, it finishes what an
# earlier run left, and does nothing once all is done. The first signing
# after it may ask to let codesign use the key: choose Always Allow.
set -eu

name="xf local"
keychain="$HOME/Library/Keychains/login.keychain-db"

dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT

if security find-certificate -c "$name" -p "$keychain" >"$dir/cert.pem" 2>/dev/null; then
	echo "\"$name\" is in the login keychain already"
else
	cat >"$dir/cert.conf" <<CONF
[req]
distinguished_name = dn
x509_extensions = ext
prompt = no
[dn]
CN = $name
[ext]
basicConstraints = critical,CA:false
keyUsage = critical,digitalSignature
extendedKeyUsage = critical,codeSigning
CONF
	# macOS's own openssl (LibreSSL): its .p12 is one security import reads.
	/usr/bin/openssl req -x509 -newkey rsa:2048 -nodes -days 3650 \
		-config "$dir/cert.conf" -keyout "$dir/key.pem" -out "$dir/cert.pem" 2>/dev/null
	/usr/bin/openssl pkcs12 -export -inkey "$dir/key.pem" -in "$dir/cert.pem" \
		-name "$name" -passout pass:xf -out "$dir/cert.p12"
	security import "$dir/cert.p12" -k "$keychain" -P xf -T /usr/bin/codesign
fi

# Trusted for code signing, also when an earlier run stopped before it.
if security find-identity -v -p codesigning "$keychain" | grep -q "\"$name\""; then
	echo "\"$name\" is trusted for code signing already"
	exit 0
fi
echo "macOS asks for your password, to trust \"$name\" for code signing"
security add-trusted-cert -r trustRoot -p codeSign -k "$keychain" "$dir/cert.pem"
echo "\"$name\" is ready; the app takes it at its next new xf (just install, then open it)"
