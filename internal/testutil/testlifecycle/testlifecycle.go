// Package testlifecycle coordinates package-level test cleanup without starting
// fixtures. Each TestMain supplies only the shared resources its package owns.
package testlifecycle

import (
	"fmt"
	"io"
	"os"
	"testing"
)

// Run runs m and then all cleanups in the supplied order, returning an exit code
// for TestMain. Cleanup errors are reported to stderr and fail successful test
// runs, but never replace an existing test failure's exit code.
func Run(m *testing.M, cleanups ...func() error) int {
	return run(m.Run, os.Stderr, cleanups...)
}

func run(tests func() int, output io.Writer, cleanups ...func() error) int {
	code := tests()
	for _, cleanup := range cleanups {
		if err := cleanup(); err != nil {
			// Reporting is best-effort; a write failure must not interrupt cleanup.
			_, _ = fmt.Fprintf(output, "Test cleanup failed: %v\n", err)
			if code == 0 {
				code = 1
			}
		}
	}
	return code
}
