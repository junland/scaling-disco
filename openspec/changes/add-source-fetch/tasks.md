# Tasks

## 1. Source selection

- [x] 1.1 Share input loading and package resolution between the commands and select sources in dependency order, unique by SHA-256. Test transitive host and target dependencies, unrelated packages, and distinct recipes with the same digest; keep the existing plan output and offline tests passing.

## 2. Verified source cache

- [x] 2.1 Derive cache paths from normalized digests and verify existing regular files. Test a valid hit, a checksum mismatch, and a non-regular entry; confirm invalid entries remain untouched.
- [x] 2.2 Stream successful HTTP responses into temporary files using a bounded, cancellable request, then verify and publish without replacing existing entries. Use a local test server and temporary cache to test valid transfers, non-200 responses, interrupted transfers, digest mismatches, and a publication race. Check that failed downloads leave no final entry or temporary file and do not damage previously verified entries.

## 3. Fetch CLI

- [x] 3.1 Wire `fetch` to the resolver and cache. Test one transfer per missing digest, no transfers for a warm cache or invalid graph, no unpacking or recipe execution, and non-zero exits with diagnostics that omit URL credentials and query values.
- [x] 3.2 Document the required flags, cache layout, corrupt-entry recovery, and why the placeholder demo recipe is plan-only. Verify the documented invocation shape using the local HTTP test fixture and run `go test ./...`.
