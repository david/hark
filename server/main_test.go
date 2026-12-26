package server_test

import (
	"testing"

	"github.com/rogpeppe/go-internal/testscript"

	"hark/harktest"
	"hark/harktest/servertest"
)

func TestMain(m *testing.M) {
	harktest.NoRaceExitSleep()
	testscript.Main(m, map[string]func(){"hark": servertest.HarkExec})
}
