// Package app is the lydite command line: the cobra tree and the way a
// command's outcome becomes a process exit code.
package app

import (
	"errors"
	"fmt"
	"os"

	"lydite/lydite/internal/ui"
)

// Run executes the lydite command line for a binary built as buildVersion and
// returns the process exit code.
func Run(buildVersion string) int {
	version = buildVersion
	root := newRootCmd()
	if err := root.Execute(); err != nil {
		// A command that reached a verdict has already printed it, and its
		// last line said what happened. Restating that as "lydite: exit
		// status N" would report a referral — which asserts nothing is
		// wrong — as a malfunction of the tool, so the verdict's own exit
		// code is returned as it is.
		var exit ui.ExitError
		if errors.As(err, &exit) {
			return exit.Code
		}
		fmt.Fprintln(os.Stderr, "lydite:", err)
		return 1
	}
	maybeNudgeUpdate()
	return 0
}
