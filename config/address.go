package config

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
	TokenCredential      = "hark-server-token"
)

// Socket is where the server listens when nothing else says so: where its clients look for it.
func Socket(getenv func(string) string) (string, error) {
	if socket := getenv("HARK_SERVER"); socket != "" {
		if strings.HasPrefix(socket, "http://") || strings.HasPrefix(socket, "https://") {
			return "", errors.New("hark-server run needs a socket; pass --socket")
		}
		return socket, nil
	}
	if dir := getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "hark.sock"), nil
	}
	return "", errors.New("no server address: set HARK_SERVER or XDG_RUNTIME_DIR")
}

// Token is what requests on TCP must have: HARK_SERVER_TOKEN, else the systemd credential's, else empty. A blank one
// counts as none.
func Token(getenv func(string) string) (string, error) {
	if token := getenv("HARK_SERVER_TOKEN"); strings.TrimSpace(token) != "" {
		return token, nil
	}
	dir := getenv(CredentialsDirectory)
	if dir == "" {
		return "", nil
	}
	data, err := os.ReadFile(filepath.Join(dir, TokenCredential))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	// The example units' credential is a lone newline when there is no credential file.
	if strings.TrimSpace(string(data)) == "" {
		return "", nil
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}
