# scaling-disco

Plan a from-source embedded Linux build without downloading sources or running build commands.

With Go 1.23 or newer, try the [example machine](examples/board.hcl) and [recipe catalog](examples/recipes/demo.hcl):

```sh
go run . plan --machine examples/board.hcl --recipes examples/recipes demo
```

The plan lists one `role:package:step key=<sha256> deps=<task IDs>` per line in dependency order. A task with no dependencies has `deps=-`. Package arguments select target builds. Recipes can request a host build of the same package separately.

## HCL inputs

- The machine file sets a `target` triple, such as `aarch64-linux-musl`, and an optional `features` map of booleans. Recipe expressions can read `machine.target` and `machine.features`; they cannot read the host environment.
- The catalog is one directory of `.hcl` files containing `package "name"` blocks. Each package needs a `version`, an HTTP(S) `source` URL with a 64-digit `sha256` checksum, and one `template` block. Package names must be unique.
- `dependency "host" "name" {}` and `dependency "target" "name" {}` explicitly select the role of each dependency. Optional `env` and `tools` maps declare environment values and tool versions as strings; the planner does not verify that those tools are installed.
- `template "autotools"` plans `./configure`, `make`, and `make install`; it accepts an optional `configure_args` list and passes `--host=<target>` for target builds. `template "script"` takes `build` and `install` command strings, which can use HCL heredocs. In both templates, fetch and unpack are planned steps only.

The example source URLs and checksums are placeholders. Task keys identify declared inputs, not verified or reproducible build artifacts.