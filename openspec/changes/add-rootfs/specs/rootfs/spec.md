# Spec Delta

## Purpose

Combines explicitly selected target packages from one successful native build run into a root filesystem directory for inspection or later image building.

## ADDED Requirements

### Requirement: Assemble explicitly selected target packages
The CLI SHALL accept `assemble --run DIR --out DIR PACKAGE [PACKAGE ...]` and copy only the named target package stages from the specified successful build run. It SHALL NOT include host packages, infer runtime dependencies, download sources, or rebuild packages.

#### Scenario: Assemble selected target packages
- **GIVEN** a successful build run contains the requested target packages and host package stages
- **WHEN** the user assembles explicitly named packages
- **THEN** the root filesystem contains their target-stage contents and excludes all host package contents

#### Scenario: Requested target stage is unavailable
- **WHEN** a requested package has no target stage in the selected build run
- **THEN** assembly fails without publishing a root filesystem

### Requirement: Merge package files without conflicts
The assembler SHALL merge shared directories only when their ordinary permission bits match. It SHALL fail on duplicate file paths, file-directory conflicts, or shared directories with different permission bits, even when duplicate files have identical contents.

#### Scenario: Packages share directories
- **GIVEN** selected packages contain the same directory paths with matching permission bits
- **WHEN** the packages are assembled
- **THEN** their files are placed under the shared directories

#### Scenario: Package paths conflict
- **GIVEN** selected packages claim the same file path, a file and directory path conflict, or a shared directory has different permission bits
- **WHEN** the packages are assembled
- **THEN** assembly fails and reports the conflicting path and packages

### Requirement: Accept only regular files and directories
The assembler SHALL copy regular files and directories, preserve their ordinary permission bits, and assign output entries to the assembling user's ownership. It SHALL reject symbolic links and special files.

#### Scenario: Package stage contains an unsupported entry
- **WHEN** a selected package stage contains a symbolic link or special file
- **THEN** assembly fails without publishing a root filesystem

### Requirement: Publish only complete root filesystems
The assembler SHALL require a destination that does not already exist and SHALL reject an output path inside the build run. It SHALL publish the destination only after all selected packages are copied successfully and SHALL remove its temporary output after a handled failure.

#### Scenario: Assembly succeeds
- **WHEN** all selected package stages are valid and conflict-free
- **THEN** the destination becomes available as a complete root filesystem directory

#### Scenario: Assembly fails
- **WHEN** validation or copying fails
- **THEN** no partial destination is published and unrelated files and build runs remain unchanged

#### Scenario: Output is inside the build run
- **WHEN** the requested output path is inside the selected build run
- **THEN** assembly fails without changing the build run
