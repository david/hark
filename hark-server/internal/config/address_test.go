package config

import (
	"os"
	"path/filepath"
	"testing"

	client "github.com/david/hark/hark-client"
)

// The server and its clients each have code of their own for this.
func TestTheServerListensWhereItsClientsLookWithTheTokenTheySend(t *testing.T) {
	credentials := func(token string) string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "hark-server-token"), []byte(token), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	unreadable := t.TempDir()
	if err := os.Mkdir(filepath.Join(unreadable, "hark-server-token"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, env := range []map[string]string{
		{},
		{"HARK_SERVER": "/a/hark.sock", "XDG_RUNTIME_DIR": "/run/user/1"},
		{"XDG_RUNTIME_DIR": "/run/user/1", "HARK_SERVER_TOKEN": "secret"},
		{"HARK_SERVER_TOKEN": " \n", "CREDENTIALS_DIRECTORY": credentials("secret\r\n")},
		{"HARK_SERVER_TOKEN": "mine", "CREDENTIALS_DIRECTORY": credentials("secret")},
		{"CREDENTIALS_DIRECTORY": credentials("\n")},
		{"CREDENTIALS_DIRECTORY": t.TempDir()},
		{"CREDENTIALS_DIRECTORY": unreadable},
	} {
		getenv := func(name string) string { return env[name] }
		for name, lookups := range map[string][2]func(func(string) string) (string, error){
			"address": {Socket, client.ServerAddress},
			"token":   {Token, client.Token},
		} {
			got, err := lookups[0](getenv)
			want, wantErr := lookups[1](getenv)
			if got != want || (err == nil) != (wantErr == nil) {
				t.Errorf("%v: the server's %s is %q, %v, and its clients' %q, %v", env, name, got, err, want, wantErr)
			}
		}
	}
}
