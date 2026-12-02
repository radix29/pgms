package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/radix29/gokit/fileutil"
)

// Password protection
//
// Saved passwords are AES-256-GCM encrypted and base64-encoded on disk
// (encryptPassword/decryptPassword). Load/Save in config.go call these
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

// loadOrCreateKey reads the encryption key from dir, generating and
// persisting a new random 256-bit key on first run.
//
// A key file that exists but isn't 32 bytes is an error, not a reason to
// generate a fresh one: overwriting it would destroy the only thing that can
// decrypt the passwords in config.json. Failing leaves the file in place to be
// restored or removed by hand; Load treats that as "no saved passwords" and
// loads everything else.
func loadOrCreateKey(dir string) ([]byte, error) {
	path := filepath.Join(dir, keyFileName)
	if key, err := readKey(path); !errors.Is(err, fs.ErrNotExist) {
		return key, err
	}

	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// Atomic and flushed, as for config.json (see fileutil.WriteAtomic), with
	// more at stake: Save creates the key before the ciphertext that depends on
	// it, so a crash leaving config.json durable and pgms.key absent or short
	// hits readKey's "expected 32" refusal next run, and every saved password
	// is lost for good.
	//
	// Create-if-absent, not replace: two instances starting on a fresh profile
	// both get here. A replacing write would leave the later key on disk while
	// the earlier instance keeps sealing with its own, making everything it
	// saves undecryptable. The loser adopts the winner's key.
	created, err := fileutil.CreateAtomic(path, key, 0o600)
	if err != nil {
		return nil, err
	}
	if !created {
		return readKey(path)
	}
	return key, nil
}

// readKey reads an existing key file; see loadOrCreateKey for why a
// wrong-sized one is an error.
func readKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	switch {
	case err != nil:
		return nil, err
	case len(key) != 32:
		return nil, fmt.Errorf("config: key file %s is %d bytes, expected 32 — "+
			"restore it from a backup or delete it to start over (saved passwords will be lost)",
			path, len(key))
	}
	return key, nil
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

// encryptPassword AES-256-GCM-encrypts c's password under key, bound to c via
// connectionAAD, with the random nonce prepended, base64-encoded behind
// aadPrefix. An empty password encrypts to "".
func encryptPassword(key []byte, c Connection) (string, error) {
	if c.Password == "" {
		return "", nil
	}
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(c.Password), connectionAAD(c))
	return aadPrefix + base64.StdEncoding.EncodeToString(sealed), nil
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
	encoded := c.Password
	if encoded == "" {
		return "", true
	}
	encoded, ok := strings.CutPrefix(encoded, aadPrefix)
	if !ok {
		return "", false
	}
	aad := connectionAAD(c)
	sealed, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", false
	}
	gcm, err := newGCM(key)
	if err != nil {
		return "", false
	}
	if len(sealed) < gcm.NonceSize() {
		return "", false
	}
	nonce, ciphertext := sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return "", false
	}
	return string(plaintext), true
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
