package main

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"runtime/debug"

	"hark/server"
)

// version is set by a release build. Go records a tag as the version itself, but not one from v2.0.0 on, as the
// module's path has no /v2.
var version string

func buildVersion() server.Version {
	v := server.Version{Version: "devel", Commit: "unknown"}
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
