package main

import (
	"flag"
	"io"
	"testing"

	"hark/client/clienttest"
	"hark/config"
)

func TestTheExampleFileHasTheServersDefaultModelAndEffort(t *testing.T) {
	got, err := config.Load(clienttest.ExampleSettings(t, "../../doc/examples/hark.toml"), true)
	if err != nil {
		t.Fatal(err)
	}
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := runServer(fs, []string{"--help"}, io.Discard); err != errHelp {
		t.Fatal(err)
	}
	if got.Server.Model != fs.Lookup("model").DefValue || got.Server.Effort != fs.Lookup("effort").DefValue {
		t.Errorf("model %q and effort %q aren't the flags' defaults", got.Server.Model, got.Server.Effort)
	}
}
