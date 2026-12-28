package server_test

import (
	"testing"

	"github.com/rogpeppe/go-internal/testscript"

	"hark/client/clienttest"
	"hark/harktest/servertest"
)

func TestMain(m *testing.M) {
	clienttest.NoRaceExitSleep()
	testscript.Main(m, map[string]func(){"hark-server": servertest.HarkExec})
}
