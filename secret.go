package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// adminSecretFile holds the password of the instance's ClickHouse admin, in the
// state directory. The module and ClickHouse both run as the module's OS user
// (db-branch-rt-clickhouse), so the file is 0600 and nobody else can read it.
const adminSecretFile = "admin.secret"

// adminSecretBytes is the size of the random password before hex encoding.
const adminSecretBytes = 32

func newAdminSecret() (string, error) {
	b := make([]byte, adminSecretBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// readAdminSecret returns the admin password of the instance. A missing file
// returns "" and no error: an instance that has not been started since the
// admin password was introduced still runs with the old, empty one, and the
// module must keep reaching it until PrepareStart replaces users.xml.
func readAdminSecret(stateDir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(stateDir, adminSecretFile))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	pw := strings.TrimSpace(string(b))
	if raw, err := hex.DecodeString(pw); err != nil || len(raw) < adminSecretBytes {
		return "", fmt.Errorf("%s is not a valid admin secret", adminSecretFile)
	}
	return pw, nil
}

// ensureAdminSecret returns the admin password, making one if there is none
// (an instance made before the password was introduced).
func ensureAdminSecret(stateDir string) (string, error) {
	pw, err := readAdminSecret(stateDir)
	if err != nil || pw != "" {
		return pw, err
	}
	return rotateAdminSecret(stateDir)
}

// rotateAdminSecret replaces the admin password with a new random one.
func rotateAdminSecret(stateDir string) (string, error) {
	pw, err := newAdminSecret()
	if err != nil {
		return "", err
	}
	if err := writeAtomicMode(filepath.Join(stateDir, adminSecretFile), pw+"\n", 0o600); err != nil {
		return "", err
	}
	return pw, nil
}
