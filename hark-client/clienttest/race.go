package clienttest

import (
	"os"
	"strings"
)

const noRaceExitSleep = "GORACE=atexit_sleep_ms=0"

// NoRaceExitSleep is for a TestMain whose tests run it as a program. Built with -race, a program sleeps a second as it
// exits, and on 2 cores those seconds took cmd/hark's tests past go test's 10-minute limit.
func NoRaceExitSleep() {
	name, value, _ := strings.Cut(noRaceExitSleep, "=")
	if _, set := os.LookupEnv(name); !set {
		os.Setenv(name, value)
	}
}
