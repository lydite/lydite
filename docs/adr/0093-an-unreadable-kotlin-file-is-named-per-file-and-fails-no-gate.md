# An unreadable Kotlin file is named per file and fails no gate

lydite reads Kotlin with gotreesitter's tables, and at v0.59.0 they do not read all valid Kotlin.
Some valid declarations come back as a tree with an error in it, and some as a tree with no error at
all in which a declaration has become an expression or an assignment and every function
inside it is absent.

**A `.kt` file is unreadable when its tree holds an error or missing node, when a top-level node
is an expression, an assignment or a loop statement, or when an infix call at any depth is named by
the keyword `fun`. The parser answers for that file, by name,
and never with an empty result. No gate fails on it. `lydite review` refers a change after which a
file that was readable at the merge-base is not, naming each such file, whether or not an exemption
covers it.**

The infix call is how a delegation loses the function after it: `class C : I by x { … }` followed by
`fun f() { … }` is read as one class delegating to `x { … } fun f() { … }`. `fun` is a hard keyword, so
no valid call is named by it, and a function named `fun` in backticks keeps them in the tree.

A gate is something the author clears by doing work. An author whose Kotlin compiles cannot clear a
misreading by the tables, short of rewriting correct code around a parser. A file that stops being
readable still has to reach a person: whatever reads it by its tree sees nothing in it, and a line
that breaks the parse would otherwise take every function in the file out of view.

## Considered Options

- **Fail on any unreadable file.** It blocks a repository on valid code, on every change, for a
  limit of lydite's own.
- **Read what the tree holds and carry on.** A file with declarations missing answers as a file
  that declares fewer of them, which reads as a clean result over code nothing looked at.
- **Trust every tree with no error node.** A declaration misread as an expression or an assignment
  passes, and its functions vanish with nothing reported.
- **Refuse an expression or a statement at any depth.** Below the top level both are ordinary code,
  so this refuses nearly every file.
- **Refuse a delegation whose delegate takes a trailing lambda.** The tables also read the class body
  as a lambda in `by a + b { … }`, which loses nothing, and `by create()` with no body loses the next
  function with no lambda on the delegate.
- **Allow only known declarations at the top level.** The tables also leave a `simple_identifier`,
  `setter`, `getter` or `annotation` there in trees that lost nothing, so this refuses readable files.
- **Refer every unreadable file a change touches.** A file the tables never could read would refer
  every change to it, though the change takes nothing out of view.

## Consequences

- A file unreadable at both revisions, or added unreadable, is not reported.
- A declaration misread inside a lambda is not detected, unless it is read as an infix call named `fun`.
