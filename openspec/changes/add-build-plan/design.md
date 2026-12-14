# Design

## Context

See proposal.md for motivation. This is a new Go CLI with no existing application architecture or recipe compatibility constraints. The plan is the boundary between HCL input and later fetch/build execution.

## Goals / Non-Goals

**Goals:**
- Keep parsing, validation, dependency resolution, task expansion, and key generation deterministic and independently testable.
- Make host-vs-target roles explicit throughout the resolved graph.
- Expose a plan that can be inspected without network access or command execution.

**Non-Goals:**
- Fetching, compiling, sandboxing, caching artifacts, or producing images.
- User-defined template functions, recipe inheritance, or layered override precedence.
- Supporting multiple recipe languages in the first version.

## Decisions

### Go CLI with HCL as the configuration front end

Use Go and HashiCorp HCL v2 to parse machine and package files into typed Go structures. Keep HCL source locations in diagnostics so invalid values point to the file and range that caused the error. Parsing produces the same typed model used by the resolver and planner; later configuration front ends must target that model rather than create a separate planning path.

HCL is selected over TOML because recipes and machine definitions need nested blocks, expressions, and readable command bodies. It is selected over a new OpenBSD-style grammar because the project would otherwise own its parser, diagnostics, formatting, and editor support while the schema is still changing. Starlark remains a possible later front end if static HCL recipes prove too restrictive.

### One catalog and explicit host/target dependency roles

The initial `plan` command reads one recipe catalog and one selected machine definition. Do not implement layering, duplicate-recipe overrides, or implicit search precedence in this slice. Package dependencies identify whether they require a host or target build; the resolver keeps those as distinct graph nodes, even when they refer to the same package name.

Resolve the transitive dependency closure, expand each package template into ordered task nodes, then topologically order the combined graph with a deterministic tie-breaker. Reject missing recipes, invalid role references, and cycles instead of returning a partial graph.

### Named built-in templates expand to concrete tasks

Recipes select a named built-in template and provide its typed parameters. Template expansion yields ordinary normalized task descriptors, so downstream planning and key generation do not need template-specific behavior. Templates are presets, not inheritance or a merge system; this bounds the first schema and avoids implicit override rules.

### Versioned content-derived task keys

Generate each key as SHA-256 over a canonical serialization of:

- The task-key schema version and normalized task descriptor after template expansion.
- Declared task inputs, including source checksums and explicitly declared environment values.
- The selected target triple, build role, and build-host platform identity when the task runs for the host.
- The keys of direct dependency tasks.

Canonical serialization sorts map keys and normalizes equivalent values. Exclude HCL whitespace/comments and undeclared ambient environment values. Bump the task-key schema version whenever a change alters task meaning or canonical encoding. This makes recipe edits invalidate only affected tasks and their dependents, while identical inputs produce stable keys.

### Planning is an offline, non-executing operation

The command only parses local configuration, resolves recipes, expands templates, and computes task keys. It must not download remote sources or invoke recipe commands. The default output is a deterministic dependency-first task listing that includes package, role, task, dependencies, and key; diagnostics go to standard error and a failed plan returns a non-zero exit status.

## Risks / Trade-offs

- **A declared-input key can miss undeclared influences** -> Keep the first template set small, require source checksums, include declared environment and tool inputs, and document that execution sandboxing is required before treating keys as a complete reproducibility guarantee.
- **HCL expressions can obscure static intent** -> Restrict expressions to fields that can be evaluated from the selected machine and explicit inputs; reject unresolved values during planning.
- **A single catalog limits reuse** -> Defer layering until the recipe schema and collision/precedence rules have real use cases; keep catalog loading separate from graph resolution.
- **Host tasks are platform-specific** -> Include the selected build-host OS/architecture in host task keys and keep it out of target task keys.