package client

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The systemd credential that has the server's token, and the variable that names its directory.
const (
	CredentialsDirectory = "CREDENTIALS_DIRECTORY"
	tokenCredential      = "hark-server-token"
)

// ClientEnv is getenv for a client of the server: HARK_SERVER falls back to server, and HARK_SERVER_TOKEN
// to the systemd credential.
func ClientEnv(getenv func(string) string, server string) (func(string) string, error) {
	token, err := Token(getenv)
	if err != nil {
		return nil, err
	}
	return func(name string) string {
		value := getenv(name)
		switch {
		case name == "HARK_SERVER" && value == "":
			return server
		case name == "HARK_SERVER_TOKEN":
			return token
		}
		return value
	}, nil
}

// Token is HARK_SERVER_TOKEN, else the systemd credential's, else empty. A blank one counts as none.
func Token(getenv func(string) string) (string, error) {
	if token := getenv("HARK_SERVER_TOKEN"); strings.TrimSpace(token) != "" {
		return token, nil
	}
	dir := getenv(CredentialsDirectory)
	if dir == "" {
		return "", nil
	}
	data, err := os.ReadFile(filepath.Join(dir, tokenCredential))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	// The example units' credential is a lone newline when there is no credential file.
	if strings.TrimSpace(string(data)) == "" {
		return "", nil
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}
