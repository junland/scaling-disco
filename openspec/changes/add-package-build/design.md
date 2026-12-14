# Design

## Context

The planner already resolves distinct host and target package nodes and expands `autotools` and `script` tasks. The fetcher stores verified archives by SHA-256. Neither command executes recipe steps. `build` adds an executor without altering their output or task keys.

## Goals / Non-Goals

- Reuse dependency resolution and task expansion rather than parsing the printed plan.
- Support native Linux builds with host-installed tools and trusted recipes.
- Defer cross-toolchains, shared sysroots, sandboxing, parallel execution, and artifact caching. Task keys do not attest to reproducible execution.

## Decisions

1. **Validate before recipes run.** Require the explicit opt-in flag and resolve the graph. Use the `cc` found on the host's PATH. Require Linux and a compiler triple whose architecture matches the running process; require the machine target to match `cc -dumpmachine` exactly, including its ABI. Document how to obtain the target for a native machine file. Do not select or install a compiler on the user's behalf.
2. **Verify local inputs and extract privately.** Use the fetcher's digest layout, opening only regular cache files. Verify a private copy of each unique archive before extracting any bytes from that copy. Extract every selected tree before running any recipe. Use Go's gzip and tar readers; accept files and directories, reject absolute or escaping paths, aliases that would overwrite files, links, and special entries. Preserve ordinary executable bits, not ownership or special mode bits. Bound unpacking to 1 GiB and 100,000 entries per archive. If all extracted content sits under a single top-level directory, run there; otherwise use the extraction root.
3. **Run steps sequentially with explicit staging.** Execute planned argument vectors directly and pass literal script bodies to `/bin/sh -c`. Use private working directories, a private HOME and TMPDIR, host PATH, and declared recipe environment values without inheriting the rest of the caller environment. Reserve `DESTDIR`, `HOME`, `TMPDIR`, `CC`, and `PATH` for the executor. Stage each package at `stage/<role>/<package>` and pass its absolute path as `DESTDIR`; pass it explicitly as a make assignment for `autotools` install. Prepend the `bin` and `usr/bin` directories of staged host dependencies to the dependent command's PATH. Automatic library discovery and sysroot merging are out of scope.
4. **Report only a completed result.** Create a fresh private run directory under `--out` and never reuse another run's files. Send command output to stderr so stdout can report the staged paths after all commands succeed. On failure or cancellation, stop later steps, terminate the running recipe's process group, and clean up only paths created for this invocation. Keep verified cache entries untouched.

## Risks / Trade-offs

- A staging convention is not a security boundary. Trusted code still has the user's filesystem and network access. Document the opt-in prominently and recommend running as an unprivileged user in a disposable environment.
- Restricting archive formats and rejecting links excludes some legitimate upstream archives. Fail with an actionable diagnostic rather than falling back to an unrestricted extractor.
- Private copies and preflight extraction cost disk space but ensure the executed source tree comes from verified bytes and avoid running any recipes on invalid input.
