# Licenses

The license of a skill is taken from, in order:

1. the `license` field of its `SKILL.md`, when it names a license (an SPDX identifier such as `MIT` or an
   expression such as `MIT OR Apache-2.0`),
2. a `LICENSE`, `LICENSE.txt`, `LICENSE.md` or `COPYING` file in the skill directory,
3. the same files at the root of its repository.

Well-known license texts (MIT, Apache-2.0, BSD, ISC, MPL, GPL, LGPL, AGPL, Unlicense, CC0, CC-BY) are
recognised and shown by their SPDX identifier; other license files are shown as *custom*. When the
`license` field is a sentence such as `Complete terms in LICENSE.txt` or a file name such as
`LICENSE-MIT`, the file it refers to decides. A license file of another well-known license than the one
the field names is ignored.

## Where licenses are shown

- Lists show the license in a `LICENSE` column (CLI) or next to the description (TUI).
- `fgk license` and <kbd>l</kbd> in the TUI (<kbd>ctrl+l</kbd> in search) print the full text:

  ```sh
  fgk license pdf                    # license of an installed skill
  fgk license anthropics/skills pdf  # …or of a skill in a repository
  ```

- The license is recorded in the [lockfile](../reference/lockfile) at install time (`no_license: true`
  for skills without one).
- Searching for a license name such as `mit` or `apache` also finds the skills under that license.
