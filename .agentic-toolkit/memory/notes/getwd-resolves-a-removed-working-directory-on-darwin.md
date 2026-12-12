---
name: getwd-resolves-a-removed-working-directory-on-darwin
kind: gotcha
description: On darwin os.Getwd still succeeds in a removed directory, so tests that chdir into a deleted temp dir to make filepath.Abs fail skip there and only run on Linux.
anchors:
  - path: source/cli/internal/stages/mutation/declaration_test.go
    blob: f1249a68c8aa
  - path: source/cli/internal/app/mutation_test.go
    blob: 23e17c993f71
confidence: suspect
---

Tests that chdir into a temp directory, remove it and expect `filepath.Abs` of a relative path to fail guard themselves with `if _, err := os.Getwd(); err == nil { t.Skip }`: `internal/stages/mutation/declaration_test.go:601` and `internal/app/mutation_test.go:2687`. The candidate reports that on darwin `os.Getwd` still resolves the removed directory under Go 1.26 and 1.27 (so `Abs` succeeds and the tests skip), while Linux's getcwd returns ENOENT. The skip guards were read; the darwin behaviour itself was not reproduced here, hence `suspect`. A green local run on a Mac therefore proves nothing about those two paths.
