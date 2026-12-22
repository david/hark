package harktest

import "os"

// NoRaceExitSleep is for a TestMain whose tests run it as a program. Built with -race, a program sleeps a second as it
// exits, and on 2 cores those seconds took cmd/hark's tests past go test's 10-minute limit.
func NoRaceExitSleep() {
	if _, set := os.LookupEnv("GORACE"); !set {
		os.Setenv("GORACE", "atexit_sleep_ms=0")
	}
}
