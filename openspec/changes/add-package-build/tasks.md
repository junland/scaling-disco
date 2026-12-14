# Tasks

## 1. Native build entry point

- [ ] 1.1 Add `build` argument parsing and reuse package selection. Test missing opt-in, invalid graphs, unavailable native compiler, and mismatched platform or target before recipe steps run. Document the required flags, `cc -dumpmachine` target, and unsandboxed trust boundary.

## 2. Source preparation

- [ ] 2.1 Open regular cache entries and verify private copies before extracting. Test missing, corrupt, and non-regular entries without fetching or mutating the cache.
- [ ] 2.2 Extract gzip-compressed tar archives into private source trees. Test flat and single-directory trees, executable permissions, extraction limits, corrupt input, and rejection of unsafe paths, links, and special files. Document supported archive inputs.

## 3. Execution and staging

- [ ] 3.1 Drive the planned `autotools` and `script` steps, with executor-owned environment values, staged host tools on PATH, and separate `DESTDIR` paths. Verify command arguments and staged files with local fixtures that exercise both templates. Document the install convention and dependency PATH behavior.
- [ ] 3.2 Report staged paths on success and clean up invocation-owned paths on failure. Verify that a failed or canceled step stops later commands, that cancellation terminates the child process group, and that unrelated runs and cache files are preserved.

## 4. Integration verification

- [ ] 4.1 Run an end-to-end native build from locally seeded verified archives with a transitive host tool dependency. Verify staged outputs, no downloader activity, unchanged `plan` and `fetch` behavior, and passing `go test ./...` and `golangci-lint run`.
