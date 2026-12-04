---
about: "on darwin os.Getwd still succeeds after the working directory is removed, so tests that expect filepath.Abs to fail skip there"
saw:
  - source/cli/internal/stages/mutation/declaration_test.go
  - source/cli/cmd/lydite/mutation_test.go
---

`TestWithoutStateLeavesTheListingAloneWhenPathsCannotBeResolved` and `TestAStateRootThatCannotBeMadeAbsoluteSwitchesResumingOff` chdir into a temp directory, remove it and expect `filepath.Abs` of a relative path to fail. On darwin `os.Getwd` still resolves the removed directory under both Go 1.26 and 1.27, so `Abs` succeeds; on Linux getcwd returns ENOENT. Both tests skip when `os.Getwd` succeeds after the removal.
