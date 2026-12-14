# Proposal

## Why

The planner describes package tasks and the fetcher makes verified source bytes available. Neither can yet turn those bytes into staged build outputs.

## What Changes

- Add a native Linux `build` command that consumes previously fetched sources and runs trusted recipes in dependency order.
- Extract supported archives into fresh work directories and stage installs separately by package and build role.
- Require explicit opt-in to unsandboxed execution. Leave cross-compilation, toolchain provisioning, sandboxing, and image assembly for later changes.

## Capabilities

### New Capabilities

- `package-build`: Build native packages from verified local sources and stage their install outputs.

### Modified Capabilities

## Impact

- Reuses package selection, planned task descriptors, and the source cache. The existing `plan` and `fetch` behavior does not change.
- Adds a CLI execution path, a restricted archive reader, and tests using local, trusted fixtures.
