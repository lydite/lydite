# Kotlin licences are read from POMs, and an unreadable one is not grandfathered into a pass

A Gradle lockfile pins coordinates and names no licence. The POM each coordinate is published with
states one, in the publisher's own words, and no build has to run to read it.

**`lydite scan` reads the licence of each pin of a compile or runtime classpath from its POM, on
`repo1.maven.org` or `dl.google.com`, following parent POMs while none names a licence. It runs no
Gradle.** The names and URLs a POM states are mapped to SPDX identifiers through a table lydite
holds. A string the table does not know, or one that fits more than one licence, is not guessed.

**A `<license>` entry is read from its name, and from its URL alone only where the name is blank.**
A name that is not known can add terms to the licence its URL points at, as "Apache License 2.0
with Commons Clause" beside the Apache URL does, so that entry is unreadable. A known name beside
an unknown URL is read from the name. An entry whose name or URL is repeated, or has an element
inside it, is unreadable: reading one part of it can drop the words that restrict the licence.

**An entry's `<comments>` is not evaluated, and the row names the dependencies that have one.** It
is free text that can add terms to the licence, and most of it adds none, so the verdict does not
depend on it. The row quotes none of it and sends the reader to the POM. A dependency is named also
where its licence is unreadable and a declared entry states it.

The gate is [ADR 0038](0038-a-licence-policy-gates-the-licences-a-change-introduces.md)'s, against
the same policy, with one departure for a licence that cannot be read.

**A newly introduced unreadable licence fails the row. One the merge-base also carries leaves the
row `unmeasured`, never `pass`.** ADR 0038 grandfathers `unknown` like any other licence, and the
version takes no part in the pair's key. Read that way, a package whose licence cannot be read
passes at every later version, whatever it is relicensed as, on a row that reads as checked.

A fetch that gets no usable answer is not an unreadable licence. It says nothing about the
artifact, so it leaves the row `unmeasured` and is never a finding.

**Several `<license>` entries in one POM are read as a choice between them, an SPDX `OR`, even
where all of them may apply.** Any one allowed licence passes. One entry that cannot be identified
makes the whole declaration unreadable.

**`kotlin.licences.declared` states the licence of one `group:artifact` whose licence cannot be
read, with a reason. An entry has no version scope.** It never stands in for a fetch that failed,
and never replaces a licence that was read.

## Considered Options

- **Resolve the licences by running Gradle, with a licence plugin.** That runs the change's own
  build inside the scan, for a set the lockfiles already state.
- **Grandfather an unreadable licence as ADR 0038 does.** An adopting repository would see a
  passing row over dependencies nobody read.
- **Fail on every unreadable licence, grandfathered ones included.** That fails every adopting
  repository over dependencies no change of theirs introduced.
- **Read an entry from either a known name or a known URL, whatever the other says.** An unknown
  name that restricts the licence at a known URL then passes as that licence. Refusing it costs a
  harmless spelling the table lacks, which a declared entry states.
- **Read an entry with a comment as unreadable.** That fails or leaves `unmeasured` every package
  whose comment only describes its licence.
- **Show the comment's text on the row.** The publisher chooses the text and its length, so the row
  has to cut it, and a part shown can read as the whole while the restriction is in the rest.
- **Read several entries as `AND`.** A POM has no way to say which it means, and `AND` fails an
  artifact that offers a choice unless every offer is allowed.
- **A declared entry scoped to a version.** Every bump of the package would ask for the same
  statement again.

## Consequences

- The name and version of every checked dependency, private ones included, is sent to
  `repo1.maven.org` and `dl.google.com`, under a stated licence policy.
- A dependency that bundles terms, each listed as its own `<license>`, passes when one of them is
  allowed.
- A dependency whose POM restricts an allowed licence in `<comments>` alone passes, and the row
  names it. A version bump of it can clear under a `versions:` exemption with the comment unread.
- A declared entry covers every later version of its package, a relicensed one included, for as
  long as that version's licence cannot be read.
- A component with one grandfathered unreadable licence has no passing licence row until the
  package moves to a readable version or an entry states its licence, and a
  `versions: patch-and-minor` exemption does not apply beside it.
- A repository outage leaves the row `unmeasured`, which does not fail the scan.
- A module locked for the first time has nothing at the merge-base, so its dependencies count as
  introduced: a repository turning on dependency locking resolves its disallowed and unreadable
  licences in that change.
