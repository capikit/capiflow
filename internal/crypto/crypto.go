// Package crypto is the vault of capiflow's secrets. What seals and opens them is in
// github.com/capikit/kit/vault; here is whose they are and where the master key
// comes from.
package crypto

import (
	"crypto/cipher"

	"github.com/capikit/kit/vault"
)

// Environment variables that carry the master key.
const (
	EnvMasterKey     = "CAPIFLOW_MASTER_KEY"
	EnvMasterKeyFile = EnvMasterKey + "_FILE"
)

// program is part of all that was ever sealed: its name never changes.
var program = vault.Program{Name: "capiflow", Env: EnvMasterKey}

type (
	Vault      = vault.Vault
	DataKey    = vault.DataKey
	KeyStore   = vault.KeyStore
	MemoryKeys = vault.MemoryKeys
)

var (
	ErrNoMasterKey    = vault.ErrNoMasterKey
	ErrWrongMasterKey = vault.ErrWrongMasterKey
)

// GenerateKey returns a new random master key, base64-encoded.
func GenerateKey() string { return vault.GenerateKey() }

// MasterKeyFromEnv reads the master key from the environment.
func MasterKeyFromEnv() ([]byte, error) { return program.MasterKey() }

// ParseKey decodes a key given directly or in a file. name is used in errors.
func ParseKey(value, file, name string) ([]byte, error) { return program.ParseKey(value, file, name) }

// NewVault builds a vault over store with the given 32-byte master key.
func NewVault(masterKey []byte, store KeyStore) (*Vault, error) { return program.New(masterKey, store) }

// IsSealed reports whether data was sealed by a vault.
func IsSealed(data []byte) bool { return vault.IsSealed(data) }

// MasterCipher, Unwrap and Wrap are for a change of the master key.
func MasterCipher(masterKey []byte) (cipher.AEAD, error) { return vault.MasterCipher(masterKey) }

func Unwrap(kek cipher.AEAD, k *DataKey) ([]byte, error) { return program.Unwrap(kek, k) }

func Wrap(kek cipher.AEAD, id, ws string, raw []byte) ([]byte, error) {
	return program.Wrap(kek, id, ws, raw)
}

// TestVault returns a vault with a random master key and in-memory key store.
func TestVault() *Vault { return program.Temporary() }
