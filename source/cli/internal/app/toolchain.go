package app

import (
	"context"
	"io"

	"lydite/lydite/internal/config"
	testrun "lydite/lydite/internal/test/run"
	"lydite/lydite/internal/toolchain"
)

// ensureToolchains is testrun.EnsureToolchains, with its diagnostics on stderr.
func ensureToolchains(ctx context.Context, stderr io.Writer, dir string, cfg config.Config, units []toolchain.Unit) (toolchain.Envs, error) {
	return testrun.EnsureToolchains(ctx, stderr, dir, cfg, units)
}
