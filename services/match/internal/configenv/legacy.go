// Package configenv rejects stale deployment settings before a process opens state.
package configenv

import (
	"fmt"
	"os"
	"strings"
)

func RejectLegacy(environ []string) error {
	for _, item := range environ {
		name, _, _ := strings.Cut(item, "=")
		if strings.HasPrefix(name, "CYBERFIELD_") {
			return fmt.Errorf("legacy setting %s: convert configuration with sysfield migrate-config before starting this release", name)
		}
	}
	return nil
}

// MustUseCurrent runs at executable entry, before configuration or external I/O.
func MustUseCurrent() {
	if err := RejectLegacy(os.Environ()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}
