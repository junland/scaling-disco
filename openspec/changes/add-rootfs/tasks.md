# Tasks

## 1. CLI and input resolution

- [ ] 1.1 Add `assemble --run DIR --out DIR PACKAGE [PACKAGE ...]`, validate required arguments, resolve only requested target stages, and reject output paths inside the run; verify CLI tests cover missing arguments, missing stages, and run containment.
- [ ] 1.2 Document the assemble command, output behavior, and exclusions in the README; verify the documented invocation matches the CLI help and an integration test.

## 2. Stage merging and validation

- [ ] 2.1 Copy regular files and directories from selected target stages without following links, preserving ordinary permission bits and using the assembling user's ownership; verify tests cover shared directories with matching modes, file contents, and permissions.
- [ ] 2.2 Detect duplicate files, file/directory conflicts, and shared directories with mismatched modes, and report the path and package names; verify tests cover identical-content duplicate files and each conflict type.
- [ ] 2.3 Reject symbolic links and special files; verify tests confirm unsupported entries fail with a useful diagnostic and do not alter the source run.

## 3. Complete output publication

- [ ] 3.1 Build in a temporary sibling directory and publish with atomic no-replace behavior; remove temporary output on handled failures and preserve existing destinations; verify tests cover successful publication, pre-existing destinations, and cleanup after copy or publication errors.
- [ ] 3.2 Add end-to-end CLI coverage proving host stages are excluded and a failed assembly leaves no partial destination; verify the focused integration tests pass.

## 4. Integration verification

- [ ] 4.1 Run `go test -race ./...`, `go vet ./...`, and strict OpenSpec validation for `add-rootfs`; verify all commands pass and the change status reports all required artifacts complete.
