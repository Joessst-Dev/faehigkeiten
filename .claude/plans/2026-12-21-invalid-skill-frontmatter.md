# Invalid SKILL.md Frontmatter Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Skills whose `SKILL.md` frontmatter is not valid YAML are read leniently where possible (as Claude Code reads them) and otherwise reported with the file and the parse error instead of "not found".

**Architecture:** `skill.Parse` retries a failed YAML parse once with top-level plain values quoted and marks such skills `Lenient`; what still fails becomes a `*skill.FrontmatterError`. `skill.Discover` returns a `Discovery` holding both the skills and the `Invalid` ones, `app.LoadedSource` carries `Invalid`, and every lookup by name or path (bundle install, `install <src> <name>`, adopt, restore, update) reports an invalid match before "not found". CLI, TUI and `bundle repo check` print warnings for lenient skills and for invalid ones nobody named.

**Tech Stack:** Go, `gopkg.in/yaml.v3`, cobra, Bubble Tea, Ginkgo v2 + Gomega.

**Spec:** https://github.com/Joessst-Dev/faehigkeiten/issues/47 plus the decisions recorded under Global Constraints (lenient retry included, search index left out).

## Global Constraints

- Follow `.claude/skills/go-conventions/SKILL.md`: descriptive names, at most 2 nesting levels, functions under 80 lines, at most 2 return values, every spec split into `// given`, `// when`, `// then`.
- Skill paths are slash-separated (`path` package); disk paths go through `filepath`. CI runs on Windows too.
- Text from repositories (YAML error messages included) passes through `skill.Clean` before it is stored or printed.
- Tests never touch the network: build repositories with `testutil.InitRepo` / `testutil.Commit` / `testutil.WriteFiles`.
- Messages, verbatim (`<reason>` is the cleaned YAML error, `<file>` the slash path of the `SKILL.md` relative to its source, e.g. `skills/x/SKILL.md`, `SKILL.md` at the root):
  - `FrontmatterError`: `invalid frontmatter: <reason>`
  - a skill looked up by name or path: `<file> in <source display name> has invalid frontmatter: <reason>`
  - listing (CLI, stderr): `warning: skipping <file>: invalid frontmatter: <reason>`; TUI: `skipping <file>: invalid frontmatter: <reason>`, plus ` (and N more)` when there are more
  - lenient: `<subject> is not valid YAML (<reason>): it was read with its values quoted, as Claude Code reads it, but other agents may skip the skill`
- A skill that cannot be parsed and that the user **named** (bundle entry, `install <src> <name>`, adopt, restore) is an error (exit 1). One nobody named (`install --list`, `install --all`, a skill no bundle lists in `bundle repo check`) is a warning; `--all` still exits 0.
- Out of scope: reporting invalid skills in the search index (`internal/registry`), the TUI adopt screen's list of upstream skills, and fixing the frontmatter in `onsi/ginkgo`.
- Update the documentation together with each behaviour change (see CLAUDE.md); commit messages use the repo's `type(scope): summary` style.
- Definition of done: `make check` passes and `cd docs && npm ci && npm run build` succeeds.

## Review Focus

- A `SKILL.md` with CRLF line endings and an unquoted `: ` must be read leniently exactly like an LF one (Task 1).
- A value with `"` or `\` that is read leniently must come back character for character (Task 1).
- The retry must leave block scalars (`>`, `|`), flow collections, nested maps and comments alone (Task 1).
- YAML errors that contain newlines (type errors such as `name: {a: b}`) must be reported on one clean line (Task 1).
- A bundle entry whose path is stale (the skill moved) and whose name matches an invalid skill must get the invalid-frontmatter error, not "not found" (Task 3).

---

### Task 1: Lenient frontmatter parsing

**Files:**
- Modify: `internal/skill/skill.go`
- Test: `internal/skill/skill_test.go` (`Describe("Parse")`)

**Interfaces:**
- Consumes: nothing new.
- Produces:
  - `type FrontmatterError struct { Reason string }` with `func (e *FrontmatterError) Error() string` → `"invalid frontmatter: " + e.Reason`. `Reason` is the cleaned message of the **first** (strict) YAML error.
  - `Skill.Lenient string`: the cleaned message of the strict YAML error when the skill was read only by the retry; `""` for valid frontmatter.
  - `func (s Skill) LenientWarning(subject string) string`: the lenient message with `subject` in front, `""` when `s.Lenient == ""`.
  - `Parse` returns `*FrontmatterError` (not wrapped) when the retry fails too; `ParseFile` keeps wrapping it as `parse <file>: %w`, so callers use `errors.As`.

- [ ] **Step 1: Write the failing tests** (add `"errors"` to the imports)

```go
It("reads frontmatter with an unquoted colon in a value leniently", func() {
	// when
	parsed, err := skill.Parse([]byte("---\nname: setup\ndescription: Use when integrating a library: installing the CLI, GinkgoT()/GinkgoTB().\nversion: 1.2.0\n---\n"))

	// then
	Expect(err).NotTo(HaveOccurred())
	Expect(parsed.Name).To(Equal("setup"))
	Expect(parsed.Description).To(Equal("Use when integrating a library: installing the CLI, GinkgoT()/GinkgoTB()."))
	Expect(parsed.Version).To(Equal("1.2.0"))
	Expect(parsed.Lenient).To(Equal("yaml: line 2: mapping values are not allowed in this context"))
})

It("keeps quotes and backslashes of a value read leniently", func() {
	// when
	parsed, err := skill.Parse([]byte("---\nname: x\ndescription: Say \"hi\": C:\\tmp\n---\n"))

	// then
	Expect(err).NotTo(HaveOccurred())
	Expect(parsed.Description).To(Equal(`Say "hi": C:\tmp`))
})

It("leaves block scalars and nested maps alone when reading leniently", func() {
	// when
	parsed, err := skill.Parse([]byte("---\nname: x\ndescription: a: b\nnotes: >\n  folded: text\nmetadata:\n  version: \"2.0.1\"\n---\n"))

	// then
	Expect(err).NotTo(HaveOccurred())
	Expect(parsed.Description).To(Equal("a: b"))
	Expect(parsed.Version).To(Equal("2.0.1"))
	Expect(parsed.Lenient).NotTo(BeEmpty())
})

It("reads CRLF frontmatter leniently", func() {
	// when
	parsed, err := skill.Parse([]byte("---\r\nname: x\r\ndescription: a: b\r\n---\r\n"))

	// then
	Expect(err).NotTo(HaveOccurred())
	Expect(parsed.Description).To(Equal("a: b"))
})

It("fails on frontmatter that stays invalid when read leniently", func() {
	// when
	_, err := skill.Parse([]byte("---\nname: [unclosed\n---\n"))

	// then
	var invalid *skill.FrontmatterError
	Expect(errors.As(err, &invalid)).To(BeTrue())
	Expect(err).To(MatchError("invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"))
})

It("reports a parse error on one line", func() {
	// when
	_, err := skill.Parse([]byte("---\nname: {a: b}\n---\n"))

	// then
	var invalid *skill.FrontmatterError
	Expect(errors.As(err, &invalid)).To(BeTrue())
	Expect(invalid.Reason).To(ContainSubstring("cannot unmarshal !!map into string"))
	Expect(invalid.Reason).NotTo(ContainSubstring("\n"))
})

It("describes a skill read leniently", func() {
	// given
	parsed, err := skill.Parse([]byte("---\nname: x\ndescription: a: b\n---\n"))
	Expect(err).NotTo(HaveOccurred())

	// when
	warning := parsed.LenientWarning("skills/x/SKILL.md")

	// then
	Expect(warning).To(Equal("skills/x/SKILL.md is not valid YAML (yaml: line 2: mapping values are not allowed in this context): it was read with its values quoted, as Claude Code reads it, but other agents may skip the skill"))
	Expect(skill.Skill{}.LenientWarning("SKILL.md")).To(BeEmpty())
})
```

Also add `Expect(parsed.Lenient).To(BeEmpty())` to the existing spec "reads name, description and top-level version".

- [ ] **Step 2: Run them to see them fail**

Run: `go run github.com/onsi/ginkgo/v2/ginkgo --focus "Parse" ./internal/skill`
Expected: compile failure (`skill.FrontmatterError`, `Lenient`, `LenientWarning` undefined).

- [ ] **Step 3: Implement the retry in `internal/skill/skill.go`**

In `Parse`, on a failing `yaml.Unmarshal(block, &fields)`, unmarshal `quoteValues(block)` into a fresh `frontmatter`. If that works, build the skill from it and set `Lenient` to `Clean(strictErr.Error())`; if not, return `&FrontmatterError{Reason: Clean(strictErr.Error())}`. Keep `Parse` under 80 lines by moving the field mapping into a helper. `quoteValues` is the one algorithm the tests do not fully pin:

```go
// topLevelValue matches a "key: value" line at the top level of the frontmatter.
var topLevelValue = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*):[ \t]+(\S.*?)[ \t]*$`)

// quoteValues returns block with the value of every top-level key that
// starts as a plain scalar written as a double-quoted string, as Claude
// Code does before it gives up on a SKILL.md.
func quoteValues(block []byte) []byte
```

Rules: lines that do not match `topLevelValue` (indented lines, list items, comments, blank lines, keys without a value) stay as they are; a value whose first character is one of `"'[{|>&*!%@#` or a backtick stays as it is; any other value becomes `key: "value"` with `\` written as `\\` and `"` as `\"`. `extractFrontmatter` already strips `\r` (bufio line scanning), so CRLF needs no extra code.

`LenientWarning(subject)` is `fmt.Sprintf("%s is not valid YAML (%s): it was read with its values quoted, as Claude Code reads it, but other agents may skip the skill", subject, s.Lenient)`, or `""` when `s.Lenient == ""`.

- [ ] **Step 4: Run the package's tests**

Run: `go run github.com/onsi/ginkgo/v2/ginkgo ./internal/skill`
Expected: all specs pass. The existing Discover specs still see `skills/broken` (`name: [unclosed`) as unreadable.

- [ ] **Step 5: Commit**

```bash
git add internal/skill/skill.go internal/skill/skill_test.go
git commit -m "fix(skills): read SKILL.md frontmatter with unquoted colons leniently"
```

---

### Task 2: Discover reports skills it cannot parse

**Files:**
- Modify: `internal/skill/skill.go` (`Discover`)
- Modify (callers, mechanical): `internal/app/app.go` (`LoadedSource`, `Load`), `internal/app/bundlerepo.go` (`BundleDir.Skills`, `Unlisted`), `internal/registry/registry.go` (`scan`), `internal/cli/bundle_repo.go` (`unlistedSelectors`)
- Test: `internal/skill/skill_test.go` (`Describe("Discover")`), `internal/app/retrack_test.go` (`installHashed` uses `found.Skills`)

**Interfaces:**
- Consumes: `*FrontmatterError` from Task 1.
- Produces:
  - `type Discovery struct { Skills []Skill; Invalid []Invalid }`. Both are sorted by path.
  - `type Invalid struct { Path, Dir string; Err *FrontmatterError }`. `Path` is relative to the scanned root and slash-separated, `Dir` is absolute.
  - `func (i Invalid) File() string` → `path.Join(i.Path, FileName)` (`"SKILL.md"` for the root).
  - `func (i Invalid) String() string` → `i.File() + ": " + i.Err.Error()`.
  - `func Discover(root string) (Discovery, error)`.
  - `app.LoadedSource` gains `Invalid []skill.Invalid`, filled by `App.Load`.
  - `func (d *BundleDir) Skills() (skill.Discovery, error)`. `Unlisted()` keeps its signature in this task and uses `.Skills`.

- [ ] **Step 1: Write the failing tests** (change the existing Discover specs to `found, err := skill.Discover(root)` and read `found.Skills`)

```go
It("reports skills whose frontmatter cannot be parsed", func() {
	// when
	found, err := skill.Discover(root)

	// then
	Expect(err).NotTo(HaveOccurred())
	Expect(found.Invalid).To(HaveExactElements(SatisfyAll(
		HaveField("Path", "skills/broken"),
		HaveField("Dir", filepath.Join(root, "skills", "broken")),
	)))
	Expect(found.Invalid[0].String()).To(Equal("skills/broken/SKILL.md: invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"))
})

It("does not report skills nested in a skill that cannot be parsed", func() {
	// given
	Expect(testutil.WriteFiles(root, map[string]string{"skills/broken/examples/SKILL.md": testutil.SkillMD("example", "", "")})).To(Succeed())

	// when
	found, err := skill.Discover(root)

	// then
	Expect(err).NotTo(HaveOccurred())
	Expect(found.Skills).NotTo(ContainElement(HaveField("Name", "example")))
})

It("finds skills read leniently", func() {
	// given
	Expect(testutil.WriteFiles(root, map[string]string{"skills/colon/SKILL.md": "---\nname: colon\ndescription: Use when wiring: install it.\n---\n"})).To(Succeed())

	// when
	found, err := skill.Discover(root)

	// then
	Expect(err).NotTo(HaveOccurred())
	Expect(found.Skills).To(ContainElement(SatisfyAll(HaveField("Path", "skills/colon"), HaveField("Lenient", Not(BeEmpty())))))
	Expect(found.Invalid).To(HaveLen(1))
})

It("names the SKILL.md of an invalid root skill", func() {
	// given
	single := GinkgoT().TempDir()
	Expect(testutil.WriteFiles(single, map[string]string{"SKILL.md": "---\nname: [unclosed\n---\n"})).To(Succeed())

	// when
	found, err := skill.Discover(single)

	// then
	Expect(err).NotTo(HaveOccurred())
	Expect(found.Invalid).To(HaveLen(1))
	Expect(found.Invalid[0].File()).To(Equal("SKILL.md"))
})
```

In the existing spec "skips skills whose path contains control characters", also write `"worse\x1b[2J/SKILL.md": "---\nname: [unclosed\n---\n"` and assert `Expect(found.Invalid).NotTo(ContainElement(HaveField("Path", ContainSubstring("worse"))))`.

- [ ] **Step 2: Run them to see them fail**

Run: `go run github.com/onsi/ginkgo/v2/ginkgo --focus "Discover" ./internal/skill`
Expected: compile failure (`Discovery` fields undefined).

- [ ] **Step 3: Implement `Discover(root string) (Discovery, error)`**

Move the per-file work into a small visitor type, so `Discover` stays within funlen and nesting limits. When `ParseFile` fails with a `*FrontmatterError` (`errors.As`), apply the same control-character path check as for a valid skill, record an `Invalid`, and return `filepath.SkipDir` unless the directory is the root, exactly like a valid skill. Other errors (unreadable files) are still skipped silently. Then update the callers listed under **Files**: `App.Load` fills `Skills` and `Invalid`, `registry.scan` and `unlistedSelectors` use `.Skills`, and `retrack_test.go` uses `found.Skills`.

- [ ] **Step 4: Build and run the affected suites**

Run: `go build ./... && go vet ./... && go run github.com/onsi/ginkgo/v2/ginkgo ./internal/skill ./internal/app ./internal/registry ./internal/cli`
Expected: build succeeds and all specs pass.

- [ ] **Step 5: Commit**

```bash
git add internal/skill internal/app internal/registry internal/cli
git commit -m "fix(skills): report skills whose SKILL.md cannot be parsed from discovery"
```

---

### Task 3: Lookups report invalid skills instead of "not found"

**Files:**
- Modify: `internal/app/app.go` (`LoadedSource.Select`, `invalidError`), `internal/app/bundle.go` (`findBundleSkill`, `loadBundle`), `internal/app/resolve.go` (`Upstream`), `internal/app/restore.go` (`restoreSource`), `internal/app/bundlerepo.go:46` and `internal/app/preview.go:115` (use `loaded.Select`), `internal/update/update.go` (`compare`)
- Test: `internal/app/app_test.go`, `internal/app/bundle_test.go`, `internal/update/update_test.go`

**Interfaces:**
- Consumes: `LoadedSource.Invalid`, `Invalid.File()`, `Invalid.Err`, `*skill.FrontmatterError` (Tasks 1–2).
- Produces:
  - `func (l LoadedSource) Select(names []string) ([]skill.Skill, error)`: like the package-level `Select`, which stays for callers that hold only skills. For a name that matches no skill it returns `invalidError(name)` when that is non-nil, and otherwise the existing `skill %q not found in source`.
  - `func (l LoadedSource) invalidError(selectors ...string) error` (unexported): tries each selector in order against `l.Invalid`. A selector matches when `invalid.Path == strings.Trim(selector, "/")` or `strings.EqualFold(path.Base(invalid.Path), selector)`. It returns `fmt.Errorf("%s in %s has %w", invalid.File(), source.DisplayName(l.Checkout.URL), invalid.Err)` for the first match, and `nil` when nothing matches.
  - `func findBundleSkill(loaded LoadedSource, bundleSkill config.BundleSkill) (skill.Skill, error)`: after the existing path and unique-name matching fails, returns `loaded.invalidError(bundleSkill.Path, bundleSkill.Name)` when non-nil.
  - `Resolver.Upstream` returns `loaded.invalidError(trimmed)` for a path, or `loaded.invalidError(name)` for a name, before its "not found" error. `restoreSource` does the same with `entry.Path`, or with `entry.Name` when the path is empty.
  - `update.compare`: when `skill.LoadDir` fails with a `*skill.FrontmatterError` (`errors.As`), set `status.Err = fmt.Errorf("skill %s: %s in %s has %w", entry.Name, path.Join(entry.Path, skill.FileName), source.DisplayName(checkout.URL), frontmatterErr)`, not "no longer found".

- [ ] **Step 1: Write the failing tests**

`internal/app/app_test.go`:

```go
var _ = Describe("LoadedSource.Select", func() {
	loaded := app.LoadedSource{
		Checkout: &source.Checkout{URL: "https://github.com/onsi/ginkgo"},
		Skills:   []skill.Skill{{Name: "pdf", Path: "skills/pdf"}},
		Invalid: []skill.Invalid{{Path: "plugins/ginkgo/skills/setup",
			Err: &skill.FrontmatterError{Reason: "yaml: line 1: did not find expected ',' or ']'"}}},
	}
	const reported = "plugins/ginkgo/skills/setup/SKILL.md in onsi/ginkgo has invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"

	It("reports a skill that cannot be parsed by its directory name", func() {
		// when
		_, err := loaded.Select([]string{"Setup"})

		// then
		Expect(err).To(MatchError(reported))
	})

	It("reports a skill that cannot be parsed by its path", func() {
		// when
		_, err := loaded.Select([]string{"plugins/ginkgo/skills/setup/"})

		// then
		Expect(err).To(MatchError(reported))
	})

	It("selects the skills it could parse", func() {
		// when
		selected, err := loaded.Select([]string{"pdf"})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(selected).To(HaveExactElements(HaveField("Path", "skills/pdf")))
	})

	It("still reports unknown skills as not found", func() {
		// when
		_, err := loaded.Select([]string{"xlsx"})

		// then
		Expect(err).To(MatchError(`skill "xlsx" not found in source`))
	})
})
```

`internal/app/bundle_test.go`: add `"skills/broken/SKILL.md": "---\nname: [unclosed\n---\n"` to the files of the `one` repository in the suite's `BeforeEach` (the existing specs index items by position in their own bundle, so they are unaffected). Then, in a new `Describe("loading a bundle with a skill whose SKILL.md cannot be parsed")`:

```go
DescribeTable("reports the parse error",
	func(skillPath string) {
		// given
		bundle := config.Bundle{Name: "b", Skills: []config.BundleSkill{{Name: "broken", URL: testutil.FileURL(one), Path: skillPath}}}

		// when
		loaded, err := application.LoadBundle(context.Background(), bundle, false)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Items).To(HaveLen(1))
		Expect(loaded.Items[0].Err).To(MatchError(ContainSubstring("skills/broken/SKILL.md in ")))
		Expect(loaded.Items[0].Err).To(MatchError(ContainSubstring("has invalid frontmatter: yaml: line 1: did not find expected ',' or ']'")))
	},
	Entry("by its path", "skills/broken"),
	Entry("by its name when its path is stale", "skills/old"),
)

It("reports it to adopt", func() {
	// when
	_, err := application.NewResolver().Upstream(context.Background(), one, "", "skills/broken", "broken")

	// then
	Expect(err).To(MatchError("skills/broken/SKILL.md in one has invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"))
})
```

(`one` is a plain local path, so its display name is `one`; a `file://` URL's display name depends on the platform, hence the two substrings above.)

`internal/update/update_test.go`, next to "reports skills removed upstream":

```go
It("reports a skill whose SKILL.md upstream cannot be parsed", func() {
	// given
	Expect(testutil.Commit(repo, origin, map[string]string{"skills/ver/SKILL.md": "---\nname: [unclosed\n---\n"}, "break")).To(Succeed())

	// when
	status := checkSkill("ver")

	// then
	Expect(status.Err).To(MatchError(ContainSubstring("skills/ver/SKILL.md in ")))
	Expect(status.Err).To(MatchError(ContainSubstring("has invalid frontmatter: yaml: line 1: did not find expected ',' or ']'")))
	Expect(status.Err.Error()).NotTo(ContainSubstring("no longer found"))
})
```

- [ ] **Step 2: Run them to see them fail**

Run: `go run github.com/onsi/ginkgo/v2/ginkgo ./internal/app ./internal/update`
Expected: compile failure (`loaded.Select` undefined).

- [ ] **Step 3: Implement the interfaces above**

`loadBundle` passes the whole `loaded` source to `findBundleSkill`. Switch the app callers at `bundlerepo.go:46` and `preview.go:115` to `loaded.Select`.

- [ ] **Step 4: Run the suites**

Run: `go run github.com/onsi/ginkgo/v2/ginkgo ./internal/app ./internal/update`
Expected: all specs pass.

- [ ] **Step 5: Commit**

```bash
git add internal/app internal/update
git commit -m "fix(bundles): report skills with invalid frontmatter instead of not found"
```

---

### Task 4: CLI reports and warns

**Files:**
- Modify: `internal/cli/commands.go` (`runInstall`, `printInstallVersions`, `selectInstallSkills`, `allPins`, `installSelected`, favourite add at `:1436`), `internal/cli/bundle.go` (`installItem`)
- Modify: `docs/reference/cli.md` (`## Sources`, `## install`)
- Test: `internal/cli/cli_test.go`

**Interfaces:**
- Consumes: `LoadedSource.Select`, `LoadedSource.Invalid`, `Invalid.String()`, `Skill.LenientWarning` (Tasks 1–3).
- Produces:
  - `printInstallVersions`, `selectInstallSkills` and `allPins` take `loaded app.LoadedSource` instead of `skills []skill.Skill` and look names up with `loaded.Select`. The favourite add command uses `loaded.Select` too.
  - `func warnSkipped(out io.Writer, invalid []skill.Invalid)` writes `warning: skipping <invalid>\n` (`Invalid.String()`) per skill. `runInstall` calls it for `--list` (before the table) and for `--all`.
  - `func warnLenient(out io.Writer, installed skill.Skill)` writes `warning: <name>: <installed.LenientWarning("its SKILL.md")>\n` when `installed.Lenient != ""`. Both `installSelected` and `bundleInstaller.installItem` call it with `request.Skill` (the version actually installed), right after `applyTracking`, on `cmd.ErrOrStderr()`.

- [ ] **Step 1: Write the failing tests** in a new `Describe("skills whose SKILL.md is not valid YAML")` of `cli_test.go`

```go
BeforeEach(func() {
	Expect(testutil.Commit(repo, origin, map[string]string{
		"skills/broken/SKILL.md": "---\nname: [unclosed\n---\n",
		"skills/colon/SKILL.md":  "---\nname: colon\ndescription: Use when wiring: install it.\n---\n",
	}, "frontmatter")).To(Succeed())
})

const brokenReason = "invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"

It("lists the skills it cannot parse as skipped", func() {
	// when
	result := run("install", origin, "--list")

	// then
	Expect(result.code).To(Equal(0))
	Expect(result.out).To(ContainSubstring("skills/colon"))
	Expect(result.errOut).To(ContainSubstring("warning: skipping skills/broken/SKILL.md: " + brokenReason))
})

It("reports a named skill it cannot parse", func() {
	// when
	result := run("install", origin, "broken", "-p", project, "-a", "claude-code")

	// then
	Expect(result.code).To(Equal(1))
	Expect(result.errOut).To(ContainSubstring("skills/broken/SKILL.md in origin has " + brokenReason))
})

It("installs every skill it can parse with --all", func() {
	// when
	result := run("install", origin, "--all", "-p", project, "-a", "claude-code")

	// then
	Expect(result.code).To(Equal(0), result.errOut)
	Expect(lockedNames()).To(ConsistOf("alpha", "beta", "colon"))
	Expect(result.errOut).To(ContainSubstring("warning: skipping skills/broken/SKILL.md"))
})

It("warns when it installs a skill read leniently", func() {
	// when
	result := run("install", origin, "colon", "-p", project, "-a", "claude-code")

	// then
	Expect(result.code).To(Equal(0), result.errOut)
	Expect(filepath.Join(project, ".claude", "skills", "colon", "SKILL.md")).To(BeAnExistingFile())
	Expect(result.errOut).To(ContainSubstring("warning: colon: its SKILL.md is not valid YAML (yaml: line 2: mapping values are not allowed in this context): it was read with its values quoted, as Claude Code reads it, but other agents may skip the skill"))
})

It("skips a bundle skill whose SKILL.md has become invalid", func() {
	// given
	succeed("bundle", "add", "web", origin, "alpha", "beta")
	Expect(testutil.Commit(repo, origin, map[string]string{"skills/beta/SKILL.md": "---\nname: [unclosed\n---\n"}, "break beta")).To(Succeed())

	// when
	result := run("bundle", "install", "web", "-p", project)

	// then
	Expect(result.code).To(Equal(1))
	Expect(result.out).To(ContainSubstring("installed alpha"))
	Expect(result.errOut).To(ContainSubstring("skipping beta: skills/beta/SKILL.md in origin has " + brokenReason))
})

It("reports a restored skill whose SKILL.md has become invalid", func() {
	// given: a plain directory source has no commit, so restore reads it as it is now
	plain := filepath.Join(GinkgoT().TempDir(), "plain")
	Expect(testutil.WriteFiles(plain, map[string]string{"skills/gamma/SKILL.md": testutil.SkillMD("gamma", "G", "")})).To(Succeed())
	succeed("install", plain, "gamma", "-p", project, "-a", "claude-code")
	Expect(os.RemoveAll(filepath.Join(project, ".claude", "skills", "gamma"))).To(Succeed())
	Expect(testutil.WriteFiles(plain, map[string]string{"skills/gamma/SKILL.md": "---\nname: [unclosed\n---\n"})).To(Succeed())

	// when
	result := run("install", "-p", project)

	// then
	Expect(result.code).To(Equal(1))
	Expect(result.errOut).To(ContainSubstring("skills/gamma/SKILL.md in plain has " + brokenReason))
})
```

If the restore spec's lock entry turns out to record a commit for the plain directory, check `restore.go` before changing the spec: `restoreSource` reads the source as it is now only when the entry has no commit.

- [ ] **Step 2: Run them to see them fail**

Run: `go run github.com/onsi/ginkgo/v2/ginkgo --focus "not valid YAML" ./internal/cli`
Expected: FAIL. There is no `warning: skipping` output, the errors say `skill "broken" not found in source`, and there is no lenient warning.

- [ ] **Step 3: Implement the interfaces above** in `commands.go` and `bundle.go`.

- [ ] **Step 4: Run the CLI suite**

Run: `go run github.com/onsi/ginkgo/v2/ginkgo ./internal/cli`
Expected: all specs pass.

- [ ] **Step 5: Document it** in `docs/reference/cli.md`

Under `## Sources`, add a paragraph covering four points:
- A skill is a directory with a `SKILL.md`.
- Frontmatter that is not valid YAML (most often a `description` with an unquoted `: `) is read again with its values quoted, as Claude Code reads it, and installing such a skill prints a warning that other agents may skip it.
- A `SKILL.md` that cannot be read even then is reported with its file and the parse error wherever the skill is named.
- `install --list` and `install --all` list such files as skipped on standard error.

In `## install`, add one sentence that `--all` skips them with a warning and still succeeds.

- [ ] **Step 6: Commit**

```bash
git add internal/cli docs/reference/cli.md
git commit -m "fix(cli): report and warn about SKILL.md frontmatter that is not valid YAML"
```

---

### Task 5: `bundle repo check` reports lenient and invalid skills

**Files:**
- Modify: `internal/app/bundlerepo.go` (`Unlisted`, `checkBundleDir`, `checkBundleItems`)
- Modify: `docs/guide/bundle-repositories.md` (`### Checking a bundle repository`)
- Test: `internal/app/bundlerepo_test.go` (context "a plain directory")

**Interfaces:**
- Consumes: `BundleDir.Skills() (skill.Discovery, error)`, `Skill.LenientWarning`, `Invalid.File()`, `findBundleSkill`'s invalid error (Tasks 1–3).
- Produces:
  - `func (d *BundleDir) Unlisted() (skill.Discovery, error)`: the skills **and** invalid skills of `d` that no bundle lists. An invalid skill counts as listed when a bundle skill `Is(d.Dir, invalid.Path)`.
  - Problems, all built from the messages in Global Constraints:
    - `checkBundleItems`, for an item with `Err == nil` and `Skill.Lenient != ""`: a warning `Problem{Bundles, Skill: item.Entry.Name, Err: errors.New(item.Skill.LenientWarning(path.Join(item.Skill.Path, skill.FileName) + " in " + source.DisplayName(item.Checkout.URL))), Warning: true}`.
    - `checkBundleDir`, for each unlisted skill read leniently: a warning `Problem{Skill: name, Err: errors.New(s.LenientWarning(path.Join(s.Path, skill.FileName))), Warning: true}`. This comes after its existing "is in no bundle" warning.
    - `checkBundleDir`, for each unlisted invalid skill: a warning `Problem{Err: fmt.Errorf("%s has %w", invalid.File(), invalid.Err), Warning: true}`.
    - A listed invalid skill already arrives as an item error through `findBundleSkill` and is an error.

- [ ] **Step 1: Write the failing test**

```go
Context("with skills whose SKILL.md is not valid YAML", func() {
	BeforeEach(func() {
		Expect(testutil.WriteFiles(bundleDir.Dir, map[string]string{
			"skills/colon/SKILL.md":    "---\nname: colon\ndescription: Use when wiring: install it.\n---\n",
			"skills/broken/SKILL.md":   "---\nname: [unclosed\n---\n",
			"skills/unlisted/SKILL.md": "---\nname: unlisted\ndescription: Also: unquoted.\n---\n",
			"skills/lost/SKILL.md":     "---\nname: [unclosed\n---\n",
		})).To(Succeed())
		Expect(bundleDir.File.PutSkill("", config.BundleSkill{Name: "colon", Path: "skills/colon"})).To(Equal(config.BundleAdded))
		Expect(bundleDir.File.PutSkill("", config.BundleSkill{Name: "broken", Path: "skills/broken"})).To(Equal(config.BundleAdded))
		Expect(bundleDir.File.Save()).To(Succeed())
	})

	It("reports them, offline too", func() {
		// when
		check, err := application.CheckBundleDir(ctx, bundleDir, true)

		// then
		const lenient = " is not valid YAML (yaml: line 2: mapping values are not allowed in this context): it was read with its values quoted, as Claude Code reads it, but other agents may skip the skill"
		const broken = "invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"
		Expect(err).NotTo(HaveOccurred())
		Expect(problemsOf(check.Problems)).To(ConsistOf(
			"error: bundle team: broken: skills/broken/SKILL.md in team has "+broken,
			"warning: bundle team: colon: skills/colon/SKILL.md in team"+lenient,
			"warning: unlisted: skills/unlisted is in no bundle",
			"warning: unlisted: skills/unlisted/SKILL.md"+lenient,
			"warning: skills/lost/SKILL.md has "+broken,
		))
	})
})
```

- [ ] **Step 2: Run it to see it fail**

Run: `go run github.com/onsi/ginkgo/v2/ginkgo --focus "not valid YAML" ./internal/app`
Expected: FAIL, with the lenient and `skills/lost` problems missing.

- [ ] **Step 3: Implement the interfaces above**

Keep `checkBundleDir` under 80 lines by moving the problems about unlisted skills into a helper.

- [ ] **Step 4: Run the app and CLI suites** (the CLI prints these problems unchanged)

Run: `go run github.com/onsi/ginkgo/v2/ginkgo ./internal/app ./internal/cli`
Expected: all specs pass.

- [ ] **Step 5: Document it**

In `docs/guide/bundle-repositories.md`, under `### Checking a bundle repository`, add that the check reports skills whose `SKILL.md` cannot be parsed (an error when a bundle lists them, a warning otherwise), and warns about skills read leniently, which other agents may skip.

- [ ] **Step 6: Commit**

```bash
git add internal/app docs/guide/bundle-repositories.md
git commit -m "fix(bundles): check bundle repositories for SKILL.md frontmatter that is not valid YAML"
```

---

### Task 6: TUI shows skipped and lenient skills

**Files:**
- Modify: `internal/tui/screens_skills.go` (`skillsLoadedMsg`, `skillsScreen`, `View`), `internal/tui/screens_install.go` (`installResult`, `wizardScreen.run`, `writeDone`)
- Modify: `docs/guide/tui.md` (`## Browse repositories`, `## The install wizard`)
- Test: `internal/tui/tui_test.go`

**Interfaces:**
- Consumes: `LoadedSource.Invalid`, `Invalid.String()`, `Skill.LenientWarning` (Tasks 1–2).
- Produces:
  - `skillsLoadedMsg` gains `invalid []skill.Invalid`, and `skillsScreen` stores it as `invalid`. `View` renders one `warnStyle` line between the header and the list: `"skipping " + invalid[0].String()`, plus `fmt.Sprintf(" (and %d more)", len(invalid)-1)` when there are more. The list gets one line less height when that line is shown.
  - `installResult` gains `warning string`. `wizardScreen.run` sets it to `request.Skill.LenientWarning("its SKILL.md")` for a successful install. `writeDone` writes it as a `warnStyle` line indented by two spaces under the item's `✓` line.
  - Bundle screens need no change: `item.Err` already shows the Task 3 message on the disabled row.

- [ ] **Step 1: Write the failing tests**

```go
Context("with skills whose SKILL.md is not valid YAML", func() {
	BeforeEach(func() {
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/broken/SKILL.md": "---\nname: [unclosed\n---\n",
			"skills/colon/SKILL.md":  "---\nname: colon\ndescription: Use when wiring: install it.\n---\n",
		}, "frontmatter")).To(Succeed())
		addRepo()
	})

	It("names the skills it skipped", func() {
		// when
		view := session.flatView()

		// then
		Expect(view).To(ContainSubstring("skipping skills/broken/SKILL.md: invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"))
	})

	It("warns after installing a skill read leniently", func() {
		// given
		session.keys("down", "down", "enter", "enter", "enter", "enter") // colon, project, keep directory, agents

		// when
		session.keys("enter", "enter") // tracking + confirm

		// then
		Expect(session.flatView()).To(ContainSubstring("✓ colon"))
		Expect(session.flatView()).To(ContainSubstring("its SKILL.md is not valid YAML"))
	})
})
```

Adjust the keys only if the wizard steps for an unversioned skill differ from the spec "installs it with version tracking". The list is sorted by path: alpha, beta, colon.

- [ ] **Step 2: Run them to see them fail**

Run: `go run github.com/onsi/ginkgo/v2/ginkgo --focus "not valid YAML" ./internal/tui`
Expected: FAIL, because neither line is shown.

- [ ] **Step 3: Implement the interfaces above.**

- [ ] **Step 4: Run the TUI suite**

Run: `go run github.com/onsi/ginkgo/v2/ginkgo ./internal/tui`
Expected: all specs pass.

- [ ] **Step 5: Document it** in `docs/guide/tui.md`

Under `## Browse repositories`, add one sentence: a line above the list names skills whose `SKILL.md` cannot be parsed. Under `## The install wizard`, add one sentence: after installing, a skill read leniently shows the warning that other agents may skip it.

- [ ] **Step 6: Commit**

```bash
git add internal/tui docs/guide/tui.md
git commit -m "fix(tui): show skills skipped for invalid frontmatter and warn about lenient ones"
```

---

### Finish: verify the whole branch

- [ ] Run `make fmt`, then `make check`. Expected: build, vet, tests (`-p --race`) and lint pass.
- [ ] Run `cd docs && npm ci && npm run build`. Expected: the site builds with no dead links.
- [ ] Reproduce the issue end to end with a local repo: one valid skill, one `description` with an unquoted `: `, one `name: [unclosed`. Then:
  - `go run ./cmd/faehigkeiten install <repo> --list` lists the valid and the colon skill and warns about the broken one.
  - `install <repo> <broken>` exits 1 with the invalid-frontmatter message.
- [ ] Commit any formatting changes (tracked files only, so stray files stay out):

```bash
git add -u
git commit -m "style: gofmt"
```
