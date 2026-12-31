# Public preview checklist

The preview targets developers trying the VS Code integration on macOS or Linux. Publishing the source, distributing a binary and listing an extension on a marketplace are separate decisions. Mark a task complete only after checking the actual release candidate.

## Before making the repositories public

- [x] Retain the existing [One LSP MIT license](../LICENSE) and add the [One Code MIT license](https://github.com/polymorphicat/one-code/blob/dev/LICENSE) for project-owned code. Preserve the earlier notices in individual packages.
- [x] Identify the Kotlin grammar, snippets and configuration by originating commit and SHA-256. Include the current grant in the Kotlin VSIX.
- [x] Credit [linked libraries, standards, native comparison servers and sample projects](../THIRD_PARTY.md). Preserve generated notices in Core, the standalone server and the Web package. Recheck after dependency or target changes.
- [ ] Review published Git history, author information, issue and PR discussions, attachments, configuration examples, artifacts and links to private projects. Confirm permission for contributed and imported content. Resolve any confidential data before changing visibility.
- [ ] Choose the landing branch. Until the preview is promoted, share explicit **dev** links. GitHub renders the default branch README, community templates and license. Ensure both repositories and the pinned submodule commit are readable to the same audience.
- [ ] Configure About text and topics, enable private vulnerability reporting, name a maintainer and test the reporting path. See [security notes](../SECURITY.md).
- [ ] Confirm expected branch protections, tag permissions and the project's local build policy. Public forks and pull requests must not cause untrusted builds with maintainer credentials.

## Before distributing binaries

- [x] Document the [first jump](../README.md), [version selection](sessions.md), offline settings, optional toolchains and the [limits of language support](language-features.md).
- [ ] Build each advertised OS and architecture from a clean checkout, record the One Code and Core revisions and toolchain versions, and validate packaged license files and notices. Never label a local build as a signed release.
- [ ] Test the exact distribution with a clean profile on Apple Silicon and Intel Macs and the selected Linux targets. Include a missing CLI, a restricted folder, an offline workspace, an older running service, two windows with unsaved changes, reconnect, rollback and uninstall.
- [ ] After visibility changes, repeat a fresh clone and submodule install without repository credentials. Check that the public instructions need no private services. GitHub's automatic source ZIP omits submodule contents.
- [ ] Publish reviewed tags, release notes, target-specific assets, SHA-256 checksums and a provenance or signature policy. Keep rollback builds and their notices available. Marketplace publication additionally needs publisher ownership and separate package checks.

## During a trial

- [ ] Run [protocol regressions](../CONTRIBUTING.md) and the native comparisons for the candidate. Record false positives and missed jumps by language and build tool. Track peak RSS, retained heap, cancellation and cache growth in longer mixed-revision sessions.
- [ ] Triage reports by installation, navigation, diagnostics, edits and memory. Request minimal synthetic examples. Never ask for complete private repositories or unredacted logs.
- [ ] Define the supported release window, compatibility policy for client/server upgrades and criteria for promoting a build from preview.
