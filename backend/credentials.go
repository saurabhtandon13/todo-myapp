package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type credentials struct {
	User     string
	Password string
}

// loadCredentials returns the DB credentials and where they came from.
//
// Lookup order:
//  1. Files rendered by the Vault Agent: <dir>/db-username, <dir>/db-password
//  2. DB_USER / DB_PASSWORD env vars (local development fallback only)
func loadCredentials(dir string) (credentials, string, error) {
	user, uErr := readSecretFile(filepath.Join(dir, "db-username"))
	pass, pErr := readSecretFile(filepath.Join(dir, "db-password"))
	if uErr == nil && pErr == nil {
		return credentials{User: user, Password: pass}, "secret-store files", nil
	}

	if u, p := os.Getenv("DB_USER"), os.Getenv("DB_PASSWORD"); u != "" && p != "" {
		return credentials{User: u, Password: p}, "environment (local dev fallback)", nil
	}

	return credentials{}, "", fmt.Errorf(
		"no credentials in %s/db-username + db-password (%v) or DB_USER/DB_PASSWORD",
		dir, errors.Join(uErr, pErr))
}

func readSecretFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return v, nil
}
