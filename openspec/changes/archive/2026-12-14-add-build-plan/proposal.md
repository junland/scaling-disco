# Proposal

## Why

A from-source distro builder needs a trustworthy model of package dependencies, host/target roles, and reproducible task identities before it can safely fetch or compile anything. A dry-run planner establishes that model early and lets users inspect what a build would do without executing recipes.

## What Changes

- Add a `plan` behavior that reads HCL machine and package recipes and resolves requested packages into a deterministic host/target task graph.
- Expand named built-in build templates into explicit tasks and compute stable content-derived keys for each task.
- Report invalid configuration and dependency errors before execution; do not fetch sources or run build commands.

## Capabilities

### New Capabilities
- `build-plan`: Resolve package recipes and a machine definition into a deterministic, inspectable build plan.

### Modified Capabilities

## Impact

- Introduces the Go application, HCL configuration parsing, and the typed model shared by parsing, resolution, and planning.
- Establishes recipe, machine, task graph, and task-key contracts for later fetch and build behaviors.