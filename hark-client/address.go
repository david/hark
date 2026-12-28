package client

import (
	"errors"
	"path/filepath"
)

func ServerAddress(getenv func(string) string) (string, error) {
	if socket := getenv("HARK_SERVER"); socket != "" {
		return socket, nil
	}
	if dir := getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "hark.sock"), nil
	}
	return "", errors.New("no server address: set HARK_SERVER or XDG_RUNTIME_DIR")
}

// Over TCP, this machine's directories mean nothing to the server: a relative one is left for it to refuse, an absolute one is only cleaned.
func RequestCwd(server, cwd string) (string, error) {
	if IsURL(server) {
		if filepath.IsAbs(cwd) {
			return filepath.Clean(cwd), nil
		}
		return cwd, nil
	}
	return filepath.Abs(cwd)
}
