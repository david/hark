package main

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"hark/claude"
	"hark/client/clienttest"
	"hark/config"
)

// An update replaces the units, so a setting in one would be lost: settings go in hark.toml.
func TestTheExampleUnitsHoldNoSettings(t *testing.T) {
	for name, command := range map[string]string{"hark": "hark server run", "hark-compactor": "hark-compactor", "hark-titler": "hark-titler"} {
		data, err := os.ReadFile("../../doc/examples/" + name + ".service")
		if err != nil {
			t.Fatal(err)
		}
		if lines := strings.Split(string(data), "\n"); !slices.Contains(lines, "ExecStart=%h/.local/bin/"+command) {
			t.Errorf("%s.service doesn't run just %q", name, command)
		}
	}
}

func TestTheExampleFileHasTheServersDefaultModelAndEffort(t *testing.T) {
	got, err := config.Load(clienttest.ExampleSettings(t, "../../doc/examples/hark.toml"), true)
	if err != nil {
		t.Fatal(err)
	}
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := serverRun(fs, []string{"--help"}, io.Discard); err != errHelp {
		t.Fatal(err)
	}
	if got.Server.Model != fs.Lookup("model").DefValue || got.Server.Effort != fs.Lookup("effort").DefValue {
		t.Errorf("model %q and effort %q aren't the flags' defaults", got.Server.Model, got.Server.Effort)
	}
}

func TestTheExampleFileHasEveryClaudeSetting(t *testing.T) {
	asIs, err := claude.Load(claude.Place{Dir: "../../doc/examples"}, claude.Config{})
	if err != nil || asIs.ConfigDir != "" || asIs.Env != nil {
		t.Errorf("as it is, it gives %+v, %v; want the defaults", asIs, err)
	}
	got, err := claude.Load(claude.Place{Dir: filepath.Dir(clienttest.ExampleSettings(t, "../../doc/examples/"+claude.FileName))}, claude.Config{})
	if err != nil || got.Path != asIs.Path || got.ConfigDir == "" || got.Env == nil {
		t.Errorf("got %+v, %v; want each setting, and the default path", got, err)
	}
}
