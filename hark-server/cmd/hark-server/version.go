package main

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"runtime/debug"

	"github.com/david/hark/hark-server/internal/server"
)

// version is set by ./build and by a release build.
var version string

func buildVersion() server.Version {
	v := server.Version{Version: "devel", Commit: "unknown"}
	if info, ok := debug.ReadBuildInfo(); ok {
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
