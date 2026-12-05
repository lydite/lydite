package app

import (
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"sync"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/golang"
	"lydite/lydite/internal/ruleset"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/rust"
	"lydite/lydite/internal/secrets"
	"lydite/lydite/internal/semgrep"
	"lydite/lydite/internal/shell"
	"lydite/lydite/internal/typescript"
)

// rulesetPins is every tool pin a measurement runs, and the configuration it
// lints with, keyed by the manifest directory Dependabot watches. A pin missing
// here is one whose bump would leave the ruleset identity unmoved, which is
// what TestRulesetPinsCoverEveryDependabotDirectory guards; a pin no
// measurement runs is exempted by name there instead.
func rulesetPins() map[string]string {
	pins := map[string]string{}
	for _, owner := range []func() map[string]string{
		golang.PinnedInputs,
		runner.PinnedInputs,
		rust.PinnedInputs,
		secrets.PinnedInputs,
		semgrep.PinnedInputs,
		shell.PinnedInputs,
		typescript.PinnedInputs,
	} {
		maps.Copy(pins, owner())
	}
	return pins
}

// rulesetMemo holds one identity per scan root for the life of the process:
// the inputs are files at the root and constants in the binary, so a second
// computation could only repeat the first.
var rulesetMemo = newRulesetCache(computeRulesetIdentity)

// rulesetIdentity names the ruleset a run over root is measured under, or nil
// when one of its inputs cannot be resolved; the line on diagnostics names
// which.
func rulesetIdentity(root string, diagnostics io.Writer) *contract.Identity {
	return rulesetMemo.identity(root, diagnostics)
}

// rulesetCache memoises an identity by root. A nil answer is memoised too, so
// an input that cannot be resolved is reported once per root, not once per
// caller.
type rulesetCache struct {
	mu      sync.Mutex
	byRoot  map[string]*contract.Identity
	compute func(root string, diagnostics io.Writer) *contract.Identity
}

func newRulesetCache(compute func(string, io.Writer) *contract.Identity) *rulesetCache {
	return &rulesetCache{byRoot: map[string]*contract.Identity{}, compute: compute}
}

func (c *rulesetCache) identity(root string, diagnostics io.Writer) *contract.Identity {
	key := root
	if abs, err := filepath.Abs(root); err == nil {
		key = abs
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if id, ok := c.byRoot[key]; ok {
		return copyIdentity(id)
	}
	id := c.compute(root, diagnostics)
	c.byRoot[key] = id
	return copyIdentity(id)
}

// copyIdentity hands each caller its own value, so one caller editing what it
// was given cannot change what the next is answered.
func copyIdentity(id *contract.Identity) *contract.Identity {
	if id == nil {
		return nil
	}
	c := *id
	return &c
}

// computeRulesetIdentity resolves the identity from scratch.
//
// The configuration digested is the one config.Load answers, defaults applied,
// so a key left out and the same key spelled out at its default name one
// ruleset. Nothing here reads the environment: two runs over one tree under
// one binary agree wherever they run.
//
// A failure is named by its input alone. The loaders' own errors can quote
// what the file holds — a component's env: values among it — so they never
// reach diagnostics.
func computeRulesetIdentity(root string, diagnostics io.Writer) *contract.Identity {
	fail := func(input string) *contract.Identity {
		_, _ = fmt.Fprintf(diagnostics, "ruleset identity unavailable: %s could not be resolved\n", input)
		return nil
	}
	cfg, err := config.Load(root)
	if err != nil {
		return fail(config.FileName)
	}
	file, err := component.Load(root)
	if err != nil {
		return fail(component.FileName)
	}
	build, err := processBuild()
	if err != nil {
		return fail("the lydite version")
	}
	hash, err := ruleset.Digest(cfg, file, rulesetPins())
	if err != nil {
		return fail("the ruleset digest")
	}
	return &contract.Identity{Version: build, Hash: hash}
}
