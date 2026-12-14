# Proposal

## Why

Native builds currently leave each package in a separate staging directory. Users need a way to combine selected target packages into a root filesystem tree without copying host tools or exposing partial output when package contents conflict.

## What Changes

- Add a command to assemble explicitly selected target packages from one successful build run into a new root filesystem directory.
- Merge shared directories only when their permission bits agree. Preserve ordinary file and directory permission bits; files use the assembling user's ownership.
- Reject duplicate file paths, incompatible file and directory paths, symlinks, and special files. Remove temporary output on failure and publish the root filesystem only after successful assembly.
- Do not resolve runtime dependencies, download sources, rebuild packages, or create a bootable image.

## Capabilities

### New Capabilities

- `rootfs`: Assemble selected target package stages into a root filesystem directory.

### Modified Capabilities

## Impact

- Adds a CLI command that reads completed build-run staging directories and writes a new output directory.
- Uses the standard library only; does not change planning, fetching, or package building.
