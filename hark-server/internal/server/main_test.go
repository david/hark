package server_test

import (
	"testing"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/david/hark/hark-client/clienttest"
	"github.com/david/hark/hark-server/internal/harktest/servertest"
)

func TestMain(m *testing.M) {
	clienttest.NoRaceExitSleep()
	testscript.Main(m, map[string]func(){"hark-server": servertest.HarkExec})
}
