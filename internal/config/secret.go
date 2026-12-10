package config

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/radix29/gokit/secret"
)

// Password protection
//
// Saved passwords are AES-256-GCM encrypted and base64-encoded on disk
// (encryptPassword/decryptPassword, over gokit's secret package). Load/Save in config.go call these
// transparently, so the rest of the app only sees plaintext
// Connection.Password in memory.
//
// The key is a random 256-bit value generated on first run, stored in its own
// file (keyFileName) next to config.json, 0600 where the OS honors that, so a
// leak of config.json alone doesn't expose the passwords.
//
// This does not protect against full read access to the user's home directory,
// where both files are readable; an OS secret store (Credential Manager,
// Keychain, Secret Service) would close that gap.
//
// It does defend against *write* access becoming exfiltration. Every password
// is sealed with additional authenticated data naming its connection (see
// connectionAAD): the ciphertext is valid only for that host, port, user,
// service and TLS settings. Otherwise someone able to edit config.json could
// copy the production password onto an entry pointing at their own host and
// have pgms dial out with it, never
// decrypting anything. GCM verifies the AAD on open, so a moved or retargeted
// entry fails to decrypt.

// keyFileName is the file (in the same directory as config.json) holding
// the random AES-256 key used to encrypt saved passwords.
const keyFileName = "pgms.key"

// loadOrCreateKey is the encryption key in dir, generated on first run; see
// secret.LoadOrCreateKey for why a wrong-sized key file is an error. Load
// treats that as "no saved passwords" and loads everything else.
func loadOrCreateKey(dir string) ([]byte, error) {
	return secret.LoadOrCreateKey(filepath.Join(dir, keyFileName))
}

// aadPrefix marks a password sealed with the current binding, connectionAAD.
// A later binding gets a new prefix, and decryptPassword keeps opening this
// one, as gossms does for its v2/v3 values; an unprefixed value never opens.
const aadPrefix = "v1:"

// connectionAAD is the additional authenticated data binding a sealed password
// to its connection: the fields deciding where it is sent and how it is
// protected.
//   - Host, Port, User and Service pick the destination: a service entry can
//     supply any of the first three, so retargeting Service retargets the
//     password.
//   - SSLMode and SSLRootCert decide whether TLS is present and checked.
//     Binding them stops write access to config.json from turning TLS off
//     (sslmode=disable) and dialling with the saved password intact, a
//     downgrade needing no decryption. ExtraProperties reaches the server as
//     startup parameters; bound so no hand edit there rides on the password.
//
// Name and Database are excluded: relabelling or retargeting the database is an
// ordinary edit and must not invalidate the password.
//
// NUL-separated so ("a","bc") and ("ab","c") differ.
func connectionAAD(c Connection) []byte {
	return fmt.Appendf(nil, "pgms-connection-v1\x00%s\x00%d\x00%s\x00%s\x00%s\x00%s\x00%s",
		c.Host, c.Port, c.User, c.Service, c.SSLMode, c.SSLRootCert, c.ExtraProperties)
}

// encryptPassword seals c's password under key (secret.Seal), bound to c via
// connectionAAD, behind aadPrefix. An empty password encrypts to "".
func encryptPassword(key []byte, c Connection) (string, error) {
	sealed, err := secret.Seal(key, c.Password, connectionAAD(c))
	if err != nil || sealed == "" {
		return sealed, err
	}
	return aadPrefix + sealed, nil
}

// decryptPassword reverses encryptPassword for c's stored password. Anything
// that doesn't decode and authenticate (hand-edited JSON, a replaced key file,
// a ciphertext moved from another connection) returns ("", false). A password
// stored empty is ("", true): nothing failed.
//
// The bool prevents data loss: with "" alone, Save re-encrypted the empty
// string over the ciphertext that failed to open, destroying a copy a restored
// key file or undone hand-edit could still recover. Load keeps the original
// bytes for a false (Connection.sealed) and Save writes them back untouched.
func decryptPassword(key []byte, c Connection) (string, bool) {
	if c.Password == "" {
		return "", true
	}
	encoded, ok := strings.CutPrefix(c.Password, aadPrefix)
	// The prefix alone is not an empty password (that is stored as ""):
	// secret.Open would open "" as one, and Save then re-seal it over the
	// stored value (gossms d5a405d).
	if !ok || encoded == "" {
		return "", false
	}
	return secret.Open(key, encoded, connectionAAD(c))
}
