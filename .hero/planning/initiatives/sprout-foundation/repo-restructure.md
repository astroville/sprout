---
title: "Repo restructure into /spec /conformance /java /go /rust"
slug: repo-restructure
type: feature
status: done
size: medium
parent: sprout-foundation
tags: [restructure, monorepo, keystone, plumbing]
---
# Repo restructure into /spec /conformance /java /go /rust

## Context

This is the Phase-0 keystone of the Sprout Foundation initiative
(`.hero/planning/initiatives/sprout-foundation/spec.md`) and blocks every
other child in it. Before a second engine exists, the repo must stop being a
single-language Gradle project at the root and become a polyglot monorepo where
the format spec and the conformance corpus are *shared, language-neutral
assets* that each engine references.

Today the root **is** the Java project: `src/`, `build.gradle.kts`,
`settings.gradle.kts`, `gradlew`, `gradlew.bat`, and `gradle/wrapper/` all live
at the repo top level alongside `.hero/`. That layout has no place to put a
normative `/spec`, a shared `/conformance` corpus, or future `/go` and `/rust`
engines.

This spec also lands a decision made upstream: the conformance checksum hashes
seed-file bytes after **normalizing line endings to LF**. For that normalization
to hold across platforms, the LF rule has to be enforced at the VCS layer via
root `.gitattributes` — otherwise a Windows checkout reintroduces CRLF and every
conformance digest drifts. Wiring that rule here, at the same time the
`/conformance` tree is created, is an explicit acceptance criterion. The
Foundation spec calls out the checksum/line-ending hazard
(`SeedLoader.java:193-203` MD5-over-raw-bytes) as the reason.

This is **pure plumbing** — a relocation plus three tooling files. No Java
source is edited; no engine behavior changes.

## Goal

The existing Gradle project lives intact under `/java` and builds and tests
green from there (`cd java && ./gradlew test`) with zero source edits. The repo
root holds five top-level dirs — `/spec`, `/conformance`, `/java`, `/go`,
`/rust` (plus the pre-existing `.hero/`) — with `/spec`, `/conformance`, `/go`,
and `/rust` carrying placeholder READMEs (no code). A root `README.md` documents
the polyglot layout and where shared assets live; a root conventions section
documents how each language project references `/spec` and `/conformance` by
relative path. Root `.gitattributes` forces `*.yaml`/`*.yml` under
`/conformance/**` and the seed dirs to LF, and root `.gitignore` covers the new
language build dirs. Git history (blame) survives the move because every
relocation is a `git mv`.

## Approach

**Relocation, not rewrite.** Every tracked file in the current Java project
moves verbatim with `git mv` so blame follows. The git-tracked footprint is
exactly: `src/`, `build.gradle.kts`, `settings.gradle.kts`, `gradlew`,
`gradlew.bat`, `gradle/wrapper/gradle-wrapper.jar`,
`gradle/wrapper/gradle-wrapper.properties`. (`.hero/` is **not** git-tracked and
does not move. Root `.gitignore` and `.gitattributes` stay at root — they are
repo-wide, not Java-specific.)

**Why the build survives the move.** `settings.gradle.kts` is a single line
(`rootProject.name = "sprout"`) — no `include(...)` of subproject paths, no
`rootDir`-relative references. `build.gradle.kts` has no hardcoded relative
paths; test resources resolve via the classpath (`src/test/resources/...`), not
filesystem paths. The Gradle wrapper (`gradlew`, `gradle/wrapper/`) is
self-locating — it resolves its own directory at runtime — so moving the whole
wrapper set together keeps it functional. The move is therefore safe **as long
as the entire project tree moves as one unit** and the relative layout inside
`/java` is identical to the old root.

**Shared-asset reference convention.** `/spec` and `/conformance` are siblings
of each engine dir. From inside `/java` (or `/go`, `/rust`) the spec is
`../spec/` and the corpus is `../conformance/`. Engines never copy these assets
in; they read them by relative path from a sibling directory. This convention is
documented at the root, not buried in a language dir, because it is cross-cutting.

**`.gitattributes` is the single source of truth for line endings.** The
existing root `.gitattributes` only carries Hero merge-driver rules for `.hero/`
files. We **append** (never replace) a text-normalization block so YAML fixtures
are byte-stable across platforms. This is the load-bearing tooling change — the
`conformance-suite` child's checksum determinism depends on it being in place
before any fixture is committed.

**Empty engine dirs are placeholders only.** `/go` and `/rust` get a README (or
`.gitkeep`) so the dir is tracked, but **no build files and no code**. Those are
Tier-1 specs and out of scope here.

## Changes

1. **Create the five top-level dirs and placeholder content.**
   - `mkdir -p spec conformance go rust` (Java content arrives via `git mv` in
     step 2; `.hero/` already exists).
   - Add a one-paragraph `spec/README.md`: "Normative Sprout seed-file format
     spec and JSON-Schema live here. Authored by `spec-format-doc` /
     `seed-json-schema`. Language-neutral; every engine conforms to this."
   - Add `conformance/README.md`: "Shared conformance corpus — fixtures, SQLite
     schema, expected-state files, and the language-neutral runner contract.
     Every engine runs this identical suite. Fixtures are LF-normalized (see
     root `.gitattributes`) so checksums are byte-stable across platforms."
   - Add `go/README.md` and `rust/README.md`: "Placeholder for the Go / Rust
     Sprout engine (Tier 1). No code yet. Will reference `../spec` and
     `../conformance` by relative path."

2. **Move the Gradle project into `/java` intact via `git mv`.** Run from the
   repo root, in this order (each preserves history):
   ```
   git mv src              java/src
   git mv build.gradle.kts java/build.gradle.kts
   git mv settings.gradle.kts java/settings.gradle.kts
   git mv gradlew          java/gradlew
   git mv gradlew.bat      java/gradlew.bat
   git mv gradle           java/gradle
   ```
   `git mv` on `src/` and `gradle/` moves the whole subtree (including
   `gradle/wrapper/gradle-wrapper.jar`, `gradle-wrapper.properties`, and all of
   `src/main`, `src/test`, `src/test/resources/db/seed/*`). Do **not** edit any
   moved file. After the move `/java` is a self-contained Gradle project whose
   internal layout is byte-identical to the old root.

3. **Add a root `README.md` describing the polyglot layout.** New file at repo
   root. Sections:
   - **Layout** — a tree showing `/spec`, `/conformance`, `/java`, `/go`,
     `/rust`, `.hero/` with a one-line role for each.
   - **Shared assets** — `/spec` = normative format spec + JSON-Schema (the
     single source of truth for seed-file semantics); `/conformance` = shared
     fixtures + expected state every language engine runs identically.
   - **Engines** — `/java` is the reference engine (buildable Gradle project,
     `cd java && ./gradlew test`); `/go` and `/rust` are Tier-1 placeholders.
   - **Conventions** (can be a `## Conventions` section here or a separate
     `CONVENTIONS.md` linked from the README — keep it at root either way):
     each language engine lives in its own top-level dir and references the
     shared assets by **relative path from its sibling dir** (`../spec/`,
     `../conformance/`). Engines do not vendor or copy these assets.

4. **Append a text-normalization block to root `.gitattributes`.** Keep the
   existing Hero merge-driver block untouched; add below it:
   ```
   # >>> sprout line-ending normalization >>>
   # Seed/fixture YAML is hashed after LF normalization (conformance checksums
   # depend on byte-stability). Force LF on commit + checkout across platforms.
   conformance/**/*.yaml text eol=lf
   conformance/**/*.yml  text eol=lf
   **/db/seed/**/*.yaml  text eol=lf
   **/db/seed/**/*.yml   text eol=lf
   # <<< sprout line-ending normalization <<<
   ```
   The `**/db/seed/**` globs cover the existing Java test fixtures now under
   `java/src/test/resources/db/seed/` and any future engine's seed dirs. After
   adding the rules, run `git add --renormalize .` so the already-tracked YAML
   fixtures are re-stamped to LF in the index (a no-op if they are already LF,
   but it makes the normalization auditable in the diff).

5. **Update root `.gitignore` for the new language dirs.** The current rules
   `.gradle/` and `build/` are unanchored, so they still match `java/.gradle/`
   and `java/build/` — no change strictly required for Java, but add an explicit
   anchored entry for clarity, plus the Rust target dir:
   ```
   # Rust
   /rust/target/

   # Go (build artifacts are typically not committed; nothing to ignore yet)
   ```
   Leave the Hero-managed `.gitignore` block untouched. Go needs no ignore rules
   at this stage.

6. **Verify the build is green from the new home.** From the repo root:
   `cd java && ./gradlew test`. Expect the existing JUnit suite
   (`java/src/test/java/dev/sprout/SproutTest.java`) to compile and pass
   unchanged. This is the gating check for the whole spec — if it is not green,
   the move is not done.

## Acceptance Criteria

- THE SYSTEM SHALL place the existing Gradle project (`src/`,
  `build.gradle.kts`, `settings.gradle.kts`, `gradlew`, `gradlew.bat`,
  `gradle/`) under `/java` with no edits to any `dev.sprout` source file.
- WHEN `./gradlew test` is run from `/java` THE SYSTEM SHALL compile and pass
  the existing test suite unchanged.
- THE SYSTEM SHALL preserve git history on every moved path (each relocation is
  a `git mv`, so `git log --follow` resolves across the move).
- THE SYSTEM SHALL provide top-level `/spec`, `/conformance`, `/go`, and `/rust`
  directories, each containing a placeholder README and no engine code.
- THE SYSTEM SHALL provide a root `README.md` documenting the polyglot layout,
  where shared assets live (`/spec`, `/conformance`), and the convention that
  each engine references those assets by relative path from a sibling dir.
- THE SYSTEM SHALL force `*.yaml` and `*.yml` files under `/conformance/**` (and
  under any `db/seed` dir) to LF line endings via root `.gitattributes`, so
  conformance checksums are byte-stable across platforms.
- WHEN `git add --renormalize .` is run after the `.gitattributes` change THE
  SYSTEM SHALL produce no CRLF-introducing diff on the existing YAML fixtures.
- THE SYSTEM SHALL ignore `/rust/target/` at the repo root.
- THE SYSTEM SHALL introduce no behavioral change observable by an existing
  Sprout consumer (pure relocation + tooling).

## Boundaries

- **No Java source edits.** Not even formatting or import order. If a moved file
  needs editing to build, the move plan is wrong — stop and re-evaluate, don't
  patch the source.
- **No engine code in `/go` or `/rust`.** Placeholder READMEs only. The Go and
  Rust engines are Tier-1 specs.
- **No spec or schema content in `/spec`.** That is `spec-format-doc` and
  `seed-json-schema`. This spec creates the empty dir + README only.
- **No conformance fixtures in `/conformance`.** That is `conformance-suite`.
  This spec creates the dir, its README, and the `.gitattributes` rule that
  *future* fixtures will rely on.
- **No CI changes.** Wiring a CI job to build `/java` (and later run the corpus)
  is downstream; not in this plumbing move.
- **No Gradle multi-project conversion.** `/java` stays a standalone
  single-project build with its own wrapper. We are not introducing a root
  settings file that `include`s `:java`.

## Risks

- **Gradle wrapper / project-root breakage after the move.** Mitigated by moving
  the entire wrapper set (`gradlew`, `gradlew.bat`, `gradle/wrapper/`) together
  and keeping `/java`'s internal layout identical to the old root.
  `settings.gradle.kts` carries only `rootProject.name` (no path includes), and
  `build.gradle.kts` has no relative-path references — verified. The build-green
  check (criterion above) is the backstop.
- **`git mv` history.** Use `git mv` (not `mv` + `git add`) for every path so
  `git log --follow` and blame survive. A plain `mv` would show the files as
  deleted+added and lose blame.
- **IDE re-import required.** Moving the Gradle root invalidates IDE project
  metadata (`.idea/`, `*.iml`, `.classpath`). These are gitignored, so no repo
  impact, but the developer must re-import the Gradle project rooted at `/java`
  after the move. Note this in the root README / PR description.
- **`.gitattributes` applied too late.** If conformance fixtures were ever
  committed before the LF rule exists they could be byte-unstable. We add the
  rule *now*, before any fixture lands, and renormalize the existing seed YAML
  in the same change, so the corpus starts LF-clean. (Sequencing: this spec
  precedes `conformance-suite`, which is correct.)
- **Unanchored `.gitignore` globs.** `.gradle/` and `build/` match at any depth,
  so `/java`'s build output is still ignored — confirmed — but the added
  anchored Rust rule (`/rust/target/`) must be root-anchored so it doesn't
  accidentally ignore an unrelated `target/` elsewhere.
- **Renormalize diff noise.** `git add --renormalize .` may touch fixtures if
  any were checked out CRLF on a Windows clone. Expected and desired — review
  the diff to confirm it only flips line endings, not content.

## Kickoff

Pure-plumbing move: relocate the whole Gradle project into `/java`, stand up the
`/spec /conformance /go /rust` sibling dirs, and wire the LF `.gitattributes`
rule the conformance checksums depend on. No Java behavior change.

**Status:** done — Gradle project relocated to `/java` (history preserved), sibling dirs + READMEs created, LF `.gitattributes` wired, build green from `/java`.

**Pick up at:** run the six `git mv` operations in Change 2 (move `src`,
`build.gradle.kts`, `settings.gradle.kts`, `gradlew`, `gradlew.bat`, `gradle`
into `java/`), then `cd java && ./gradlew test` to confirm green before adding
the root README, `.gitattributes` LF block, and `.gitignore` Rust rule.

→ `/deliver repo-restructure`

**Files:** `.hero/planning/initiatives/sprout-foundation/repo-restructure.md`, `build.gradle.kts`, `settings.gradle.kts`, `.gitattributes`, `.gitignore`
**Skip:** editing any `dev.sprout` source; converting `/java` to a Gradle multi-project build; putting spec/schema/fixture content in `/spec` or `/conformance` (those are downstream children).
