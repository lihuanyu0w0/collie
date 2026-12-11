package collie

import (
	"errors"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// Allow isolated-herdr tests to re-exec the test binary directly as
	// `_herdr-guard` (identical to the production `collie _herdr-guard` path).
	if len(os.Args) > 1 && os.Args[1] == "_herdr-guard" {
		runHerdrGuard(os.Args[2:])
		return
	}
	// Keep unit tests hermetic and fast: never probe real host CLIs (`agy models`),
	// never spawn real host `herdr server` daemons, and skip artificial auth/pair
	// brute-force sleep delays. Dedicated tests (`defaults_test.go`,
	// `herdr_selfheal_test.go`, `isolated_herdr_test.go`) explicitly exercise
	// those paths with stubs or supervised child processes.
	detectInitialSettingsFn = func(_ *Server, home string) Settings {
		return defaultSettings(home)
	}
	startHerdrServerFn = func(herdrStartRequest) bool { return false }
	setFindWindowsCodex(func(string) (windowsCodexInstallation, error) {
		return windowsCodexInstallation{}, errors.New("disabled during unit tests")
	})
	authFailDelay = 0
	pairFailDelay = 0
	os.Exit(m.Run())
}
