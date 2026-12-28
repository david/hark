package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"hark/client/clienttest"
)

func TestMwExecRunsTheServerNextToIt(t *testing.T) {
	bin := clienttest.Bin(t)
	run := func(hark string, args ...string) (stdout, stderr string) {
		cmd := exec.Command(hark, append([]string{"mw", "exec"}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+clienttest.Path(bin))
		cmd.Stdin = strings.NewReader(`{"command":"echo $A; cat >&2; exit 3","env":{"A":"1"},"stdin":"in"}`)
		var out, errs strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errs
		cmd.Run()
		return out.String(), errs.String()
	}
	if out, errs := run(filepath.Join(bin, "hark"), "--max-output", "4", "--spill-dir", t.TempDir()); out != `{"exitCode":3,"stdout":"1\n","stderr":"in"}`+"\n" || errs != "" {
		t.Errorf("got %q, %q", out, errs)
	}
	if _, errs := run(filepath.Join(bin, "hark"), "--max-output", "1MB"); !strings.HasPrefix(errs, `error: invalid size "1MB"`) {
		t.Errorf("the arguments don't reach hark-server: %q", errs)
	}

	data, err := os.ReadFile(filepath.Join(bin, "hark"))
	if err != nil {
		t.Fatal(err)
	}
	alone := filepath.Join(t.TempDir(), "hark")
	if err := os.WriteFile(alone, data, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, errs := run(alone); out != "" || errs != "error: "+alone+"-server: no such file or directory: run hark's installer again\n" {
		t.Errorf("without a hark-server next to it: %q, %q", out, errs)
	}
}
