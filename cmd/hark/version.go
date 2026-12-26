package main

import (
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"

	"hark/client"
)

// version is set by a release build. Go records a tag as the version itself, but not one from v2.0.0 on, as the
// module's path has no /v2.
var version string

// build is a program's version, as hark --version and the server print it.
type build struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

func buildVersion() build {
	v := build{Version: "devel", Commit: "unknown"}
	info, ok := debug.ReadBuildInfo()
	if ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		v.Version = info.Main.Version
	}
	if ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				v.Commit = setting.Value
			}
		}
	}
	if version != "" {
		v.Version = version
	}
	return v
}

func printVersion(out io.Writer) error {
	if err := json.MarshalWrite(out, buildVersion()); err != nil {
		return err
	}
	_, err := fmt.Fprintln(out)
	return err
}

var serverVersionCommand = command{
	name:    "server version",
	summary: `→ {"version","commit"}. The running server's version; hark --version is this program's.`,
	about:   `Print the version of the server that is running, {"version","commit"}, over HARK_SERVER like every command, so also from another machine. hark --version prints the same of this program, without a server. When the two differ on the server's machine, hark was updated there and the server still runs the old one until it is restarted: systemctl --user restart hark. Running turns go on meanwhile, unless the running server is from before that was possible: release/install.sh then says to stop it first, which cuts them off. A build from a checkout has Go's version for its commit, with +dirty when it had uncommitted changes, or "devel" and "unknown" without one.`,
	run:     serverVersion,
}

func serverVersion(fs *flag.FlagSet, args []string, out io.Writer) error {
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	err := call(out, http.MethodGet, "/version", nil)
	var status *client.StatusError
	if errors.As(err, &status) && status.Code == http.StatusNotFound {
		return errors.New("the running server is too old to tell its version: update hark on its machine, or restart it if that is done")
	}
	return err
}
