# Design

## Context

The CLI loads a typed HCL catalog and resolves the package closure before building a `plan` listing. Each resolved package already has a URL and normalized SHA-256. A plan task key also includes platform and task inputs, so it is not the identity of the source bytes.

## Goals / Non-Goals

- Share package selection with `plan` without making either command parse the other's output.
- Stream and verify source bytes without buffering whole archives or exposing partial entries.
- Defer build execution, archive extraction, retry and mirror policy, cache eviction, and parallel downloading.

## Decisions

1. **Resolve once, then select sources.** Reuse the loaders and resolver for both commands. For `fetch`, walk the dependency-first order and take the first source for each digest. Equal digests identify equal bytes even if URLs or build roles differ. Use the first URL deterministically; do not silently try another on failure.
2. **Use an explicit local cache.** Store files at `<cache>/sha256/<lowercase-digest>`. Do not use any URL component as a filename. Inspect and stream-hash an existing regular file before treating it as a hit. Reject corruption and non-regular entries with a diagnostic telling the user to inspect or remove the entry. Assume a user-controlled cache, not a directory writable by untrusted users.
3. **Verify before publishing.** Use Go's HTTP client with a finite request deadline and cancellation. Require HTTP 200, stream the response bytes without automatic decompression into a temporary file in the digest directory, and hash them during the write. Close successfully before publication. Publish atomically without replacing an existing entry (for example, with a same-directory hard link), verify any entry that won a concurrent publication race, and remove temporary files on handled failures. This avoids incomplete final files without requiring locks.
4. **Report separately from execution.** Print one digest and cache path per unique source after the selection succeeds. On failure return a diagnostic naming the package or cache entry, without printing URL credentials or query values. Keep already verified blobs so retrying can reuse them.

## Risks / Trade-offs

- Hashing cache hits costs a disk read, but a filename alone cannot prove the bytes are intact.
- Concurrent fetches can transfer the same bytes more than once across invocations. Atomic publication protects the final entry; cross-process download coordination is out of scope.
- The cache requires a local filesystem that supports atomic publication. Failed writes must report an error rather than falling back to exposing partial data.
- SHA-256 verifies bytes against the recipe, not whether the recipe author or URL is trustworthy. Fetch should be run only with recipes and a cache directory the user trusts.
