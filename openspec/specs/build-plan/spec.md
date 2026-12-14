# build-plan Specification

## Purpose

Resolves package recipes and a machine definition into a deterministic build plan that users can inspect before any source is fetched or build command is run.

## Requirements

### Requirement: Resolve requested packages into a dependency graph
The planner SHALL resolve each requested package and its transitive dependencies for the selected machine, preserving whether each task builds for the host or target.

#### Scenario: Plan a package with dependencies
- **GIVEN** valid machine and package recipes for a requested package and its dependencies
- **WHEN** the user requests a plan for that package on the machine
- **THEN** the plan includes the complete dependency closure and identifies each task's host or target role

#### Scenario: Reject a dependency cycle
- **GIVEN** package recipes whose dependency graph contains a cycle
- **WHEN** the user requests a plan that reaches the cycle
- **THEN** planning fails with an error identifying the dependency cycle

### Requirement: Expand build templates into inspectable tasks
The planner SHALL expand each declared built-in build template into explicit ordered tasks in the resulting plan.

#### Scenario: Plan a templated package
- **GIVEN** a valid package recipe that selects a supported build template
- **WHEN** the user requests a plan containing that package
- **THEN** the plan shows the template's ordered tasks and their dependencies

#### Scenario: Reject an unknown template
- **GIVEN** a package recipe that names an unsupported template
- **WHEN** the user requests a plan containing that package
- **THEN** planning fails with an error identifying the package and unknown template

### Requirement: Assign stable task keys
The planner SHALL assign each task a content-derived key based on its normalized definition, declared inputs, machine target, build role, and dependency task keys. Host tasks SHALL also include the build-host platform identity; keys SHALL NOT depend on undeclared ambient host environment values.

#### Scenario: Equivalent inputs produce the same key
- **GIVEN** two plans with equivalent normalized recipes, declared inputs, machine target, build-host platform, build roles, and dependency keys
- **WHEN** the planner computes task keys
- **THEN** corresponding tasks have identical keys

#### Scenario: Changed task input changes its key
- **GIVEN** a task whose normalized definition, declared input, target, build-host platform, role, or dependency key changes
- **WHEN** the planner recomputes the plan
- **THEN** that task receives a different key

### Requirement: Validate configuration and dependencies before planning
The planner SHALL report invalid machine or package configuration, missing package dependencies, and unsupported recipe values as errors rather than emitting a partial plan.

#### Scenario: Requested dependency is missing
- **GIVEN** a requested package recipe that depends on a package absent from the recipe catalog
- **WHEN** the user requests a plan containing that package
- **THEN** planning fails and identifies the missing dependency and the package that requires it

#### Scenario: Configuration is invalid
- **GIVEN** a machine or package recipe with invalid HCL or a value that violates the recipe schema
- **WHEN** the user requests a plan using that configuration
- **THEN** planning fails with a diagnostic identifying the invalid configuration

### Requirement: Planning does not execute build work
The planner SHALL produce the resolved graph without downloading sources or running recipe build commands.

#### Scenario: Plan a package with remote source and build steps
- **GIVEN** a valid recipe that declares a remote source and build commands
- **WHEN** the user requests a plan
- **THEN** the plan is produced without network fetches or execution of the declared commands
