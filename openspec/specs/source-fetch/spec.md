# source-fetch Specification

## Purpose

Makes verified source files available locally for a resolved package selection without unpacking them or executing a build.

## Requirements

### Requirement: Fetch sources for the resolved package selection
The CLI SHALL accept `fetch --machine FILE --recipes DIR --cache DIR PACKAGE [PACKAGE ...]`, resolve the same package closure as `plan`, and validate the inputs before starting network or cache work. Fetching SHALL NOT unpack sources or run recipe commands.

#### Scenario: Fetch a package with build dependencies
- **GIVEN** a selected target package with transitive host and target dependencies and an empty cache
- **WHEN** the user runs `fetch`
- **THEN** the cache contains the verified sources for the selection and its dependencies, but not unrelated packages
- **AND** no source is unpacked and no recipe command is run

#### Scenario: Invalid dependency graph
- **WHEN** the selected packages reach a missing dependency or cycle
- **THEN** the command exits non-zero with a diagnostic and makes no network requests or cache writes

### Requirement: Reuse sources by checksum
The fetcher SHALL store one regular file per SHA-256 digest in the specified cache, verify existing entries before reuse, and report each unique digest and its cached path on success.

#### Scenario: Multiple recipes declare the same digest
- **WHEN** a single fetch selects multiple recipes or roles that declare the same digest and the entry is missing
- **THEN** only one download is needed and the command reports one cache entry for the digest

#### Scenario: Warm cache
- **WHEN** every requested digest is already cached with matching bytes
- **THEN** fetching succeeds without contacting any source server

#### Scenario: Invalid cache entry
- **WHEN** an existing entry is not a regular file or fails checksum verification
- **THEN** fetching fails with a diagnostic identifying the entry, without serving, replacing, or silently redownloading it

### Requirement: Publish only verified downloads
The fetcher SHALL make a downloaded source available at its final cache path only after the complete successful HTTP response matches the declared SHA-256. A failed transfer, checksum mismatch, or cache write error SHALL cause a non-zero exit with a diagnostic.

#### Scenario: Download succeeds
- **WHEN** a cache miss receives a complete HTTP 200 response with the expected digest
- **THEN** the final cache path becomes available with the verified bytes

#### Scenario: Download fails verification
- **WHEN** the download fails, is incomplete or interrupted, or does not match the declared digest
- **THEN** no final entry is created for that download
- **AND** temporary files are cleaned up on handled failures and any previously verified entries remain usable

#### Scenario: Source exceeds the download limit
- **WHEN** a source response exceeds 1 GiB
- **THEN** fetching fails and removes the temporary file without publishing a cache entry

#### Scenario: Warm-cache verification is canceled
- **WHEN** the operation is canceled while hashing an existing cache entry
- **THEN** fetching exits non-zero without reporting a successful result
