# Tasks

## 1. CLI and HCL inputs

- [x] 1.1 Set up the Go module and `plan` command; verify the CLI builds and its help describes required machine, recipe catalog, and package inputs.
- [x] 1.2 Define typed machine and package recipe models and load HCL with source-ranged diagnostics; verify valid recipes decode and malformed or schema-invalid recipes fail in focused tests.
- [x] 1.3 Document the initial machine and package recipe format and a `plan` invocation in README; verify the documented example is accepted by the parser tests.

## 2. Dependency resolution and task expansion

- [x] 2.1 Resolve transitive package dependencies as distinct host/target nodes and produce deterministic dependency-first ordering; verify role separation, missing dependency, and cycle cases in unit tests.
- [x] 2.2 Expand supported built-in templates into normalized ordered task descriptors and reject unknown templates; verify expansion and error cases in unit tests.

## 3. Stable task keys

- [x] 3.1 Implement versioned canonical task-key generation over normalized tasks, declared inputs, target/host platform identity, build role, and dependency keys; verify identical inputs yield identical keys and changes to each key input invalidate the affected task and dependents.

## 4. Plan command integration

- [x] 4.1 Wire parsing, validation, resolution, expansion, and key generation into deterministic plan output; verify an end-to-end fixture includes the full graph, roles, dependencies, and keys.
- [x] 4.2 Verify invalid input exits non-zero with actionable diagnostics and that planning performs no network access or recipe command execution; run the focused integration tests and `go test ./...`.