# package-build Specification

## Purpose

Turns verified local sources into staged native Linux package outputs without downloading sources or assembling an image.

## Requirements

### Requirement: Require explicit consent for native recipe execution
The CLI SHALL accept `build --machine FILE --recipes DIR --cache DIR --out DIR --allow-unsandboxed PACKAGE [PACKAGE ...]`. It SHALL validate the selection and reject unsupported hosts or non-native targets before running recipe steps. It SHALL NOT download missing sources.

#### Scenario: Opt-in is absent
- **WHEN** a user invokes `build` without `--allow-unsandboxed`
- **THEN** the CLI exits non-zero with a diagnostic about unsandboxed recipe execution and runs no recipe commands

#### Scenario: Cross build is requested
- **WHEN** the selected target differs from the native compiler target
- **THEN** the CLI rejects the build before any recipe step

### Requirement: Prepare verified source trees
The builder SHALL extract each source from the verified SHA-256 cache into a fresh private source tree. It SHALL accept gzip-compressed tar archives of regular files and directories only, reject entries that escape the source tree, and refuse links, special files, and corrupt archives.

#### Scenario: Cache entry is absent or invalid
- **WHEN** a required source is missing or fails SHA-256 verification
- **THEN** the build exits non-zero before running recipes and identifies the source that needs attention

#### Scenario: Unsupported archive entry
- **WHEN** a verified archive contains an unsafe path or unsupported entry
- **THEN** the build fails without writing outside its source tree or running a recipe

#### Scenario: Safe global PAX metadata
- **WHEN** a verified gzip tar archive contains benign global PAX metadata, as in a Git archive
- **THEN** the builder ignores that metadata and extracts the regular files and directories
- **AND** it rejects global path, link, size, or sparse-file overrides

#### Scenario: Missing tar end markers
- **WHEN** a verified gzip stream contains no tar data or a tar archive without both end markers
- **THEN** the build fails before running any recipe

### Requirement: Stage native package outputs in dependency order
The builder SHALL run the selected graph's supported recipe steps in dependency order and stage each package's installation in a separate directory for its build role. It SHALL report the staged paths only on success and SHALL NOT merge the output into the host filesystem or a shared sysroot.

#### Scenario: Successful package build
- **GIVEN** a native package with a host tool dependency and verified local archives
- **WHEN** the user opts in and builds the package
- **THEN** the host tool is built first and is available to the dependent recipe
- **AND** the reported result contains distinct staging directories for the host tool and target package

#### Scenario: Recipe step fails
- **WHEN** a recipe step exits non-zero or is interrupted
- **THEN** the build exits non-zero with the package role and failing step, does not run later steps, and reports no successful build result
