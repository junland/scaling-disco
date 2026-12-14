# scaling-disco

Plan a from-source embedded Linux build, fetch verified sources, and stage native packages. The `plan` command stays offline.

With Go 1.23 or newer, try the [example machine](examples/board.hcl) and [recipe catalog](examples/recipes/demo.hcl):

```sh
go run . plan --machine examples/board.hcl --recipes examples/recipes demo
```

The plan lists one `role:package:step key=<sha256> deps=<task IDs>` per line in dependency order. A task with no dependencies has `deps=-`. Package arguments select target builds. Recipes can request a host build of the same package separately.

## Fetch sources

Use your own catalog with reachable source URLs and matching SHA-256 checksums. The [example catalog](examples/recipes/demo.hcl) uses placeholder URLs and checksums, so use it with `plan` only.

```sh
go run . fetch --machine examples/board.hcl --recipes path/to/recipes --cache .source-cache my-package
```

`--machine`, `--recipes`, `--cache`, and at least one package name are required. The machine selects the package configuration, the recipe directory supplies the catalog, and the cache directory holds downloads. `fetch` includes the selected packages' transitive host and target dependencies. It does not unpack sources or run recipes.

Files are stored at `<cache>/sha256/<lowercase-digest>`. Successful output lists one `sha256=<digest> path="<file>"` line per unique source. A valid cached file is reused without a network request. On a cache miss the request has a five-minute deadline and a 1 GiB download limit; the final filename is published only after the checksum matches.

If a cache entry fails verification, `fetch` stops and leaves it untouched. Inspect or move the reported entry out of the cache, then rerun `fetch` to download it again. Use a user-controlled local cache directory and only fetch recipes you trust.

## Build native packages

Builds require Linux and a native `cc` on PATH. Set the machine file's `target` to the exact output of `cc -dumpmachine`, and use `fetch` first to populate the source cache.

```sh
go run . build --machine native.hcl --recipes path/to/recipes --cache .source-cache --out builds --allow-unsandboxed my-package
```

All shown flags and at least one package name are required. **Builds are not sandboxed.** Recipe commands have your filesystem and network access. Only build recipes and sources you trust, as an unprivileged user in a disposable environment. Cross-compilation is not supported.

`build` never fetches missing sources. It verifies private copies of the cache entries, then unpacks a separate source tree for each package and role before any recipe runs; it removes the private archives after extraction. Archives must be gzip-compressed tar containing only regular files and directories, with at most 1 GiB of expanded tar data and 100,000 entries per archive. Benign global PAX metadata used by Git archives is accepted. Links, special files, unsafe metadata, and paths that escape or overwrite files are rejected. File execute bits are preserved; ownership and special mode bits are not. A single top-level directory becomes the recipe working directory; otherwise the recipe runs at the extraction root.

Recipes install into `$DESTDIR` under the new run's `stage/<role>/<package>` directory. Autotools installs also get `DESTDIR` as a `make` argument. The builder sets `DESTDIR`, `HOME`, `TMPDIR`, `CC`, and `PATH`; other environment values come only from the recipe's `env`. The `bin` and `usr/bin` directories of staged host dependencies go before the host PATH, including transitive dependencies. When a selected package needs a staged host tool, the `--out` path cannot contain `:` because Linux uses it to separate PATH entries. Staging directories are not merged, and the builder does not set up library search paths.

Recipe output goes to stderr. On success, stdout lists one `role:package path="<staging directory>"` line per package in dependency order. A failure or interruption stops the build and removes its private run directory, leaving the cache and other runs untouched.

## HCL inputs

- The machine file sets a `target` triple, such as `aarch64-linux-musl`, and an optional `features` map of booleans. Recipe expressions can read `machine.target` and `machine.features`; they cannot read the host environment.
- The catalog is one directory of `.hcl` files containing `package "name"` blocks. Each package needs a `version`, an HTTP(S) `source` URL with a 64-digit `sha256` checksum, and one `template` block. Package names must be unique.
- `dependency "host" "name" {}` and `dependency "target" "name" {}` explicitly select the role of each dependency. Optional `env` and `tools` maps declare environment values and tool versions as strings; the planner does not verify that those tools are installed.
- `template "autotools"` plans `./configure`, `make`, and `make install`; it accepts an optional `configure_args` list and passes `--host=<target>` for target builds. `template "script"` takes `build` and `install` command strings, which can use HCL heredocs. The planner lists fetch and unpack steps without executing them.

Task keys identify declared inputs, not verified or reproducible build artifacts. Source cache entries use the source checksum, not the task key.