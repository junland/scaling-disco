# Proposal

## Why

The planner identifies sources and their checksums but leaves them on remote servers. A separate fetch command can make verified source files available locally before any unpacking or build work begins.

## What Changes

- Add `fetch --machine FILE --recipes DIR --cache DIR PACKAGE [PACKAGE ...]` to fetch the requested packages and their resolved host and target dependencies.
- Reuse a verified local cache entry by SHA-256, regardless of which package or build role refers to it.
- Keep `plan` offline and unchanged. Fetching does not unpack archives, execute recipes, or produce images.

## Capabilities

### New Capabilities

- `source-fetch`: Download and cache the verified source bytes for a resolved package selection.

### Modified Capabilities

## Impact

- Reuses the Go CLI, HCL source declarations, and package resolver. No recipe schema change or new runtime dependency is needed.
- Adds network and filesystem writes only for the explicit `fetch` command.
