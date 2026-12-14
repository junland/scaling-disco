package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type packageSelection struct {
	machine machine
	catalog map[string]recipe
	order   []packageID
}

// loadSelection loads the machine and catalog, then resolves the packages needed by the requested targets.
func loadSelection(machinePath, recipesDir string, requested []string) (packageSelection, error) {
	m, err := loadMachine(machinePath)
	if err != nil {
		return packageSelection{}, err
	}
	catalog, err := loadCatalog(recipesDir, m)
	if err != nil {
		return packageSelection{}, err
	}
	order, err := resolvePackages(catalog, requested)
	if err != nil {
		return packageSelection{}, err
	}
	return packageSelection{machine: m, catalog: catalog, order: order}, nil
}

// orderedPackages returns a sorted, deduplicated copy ordered by role and package name.
func orderedPackages(ids []packageID) []packageID {
	ids = slices.Clone(ids)
	slices.SortFunc(ids, func(a, b packageID) int {
		if order := cmp.Compare(a.Role, b.Role); order != 0 {
			return order
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return slices.Compact(ids)
}

// resolvePackages returns the dependency-first order for the requested targets, keeping host and target builds distinct.
func resolvePackages(catalog map[string]recipe, requested []string) ([]packageID, error) {
	active := make(map[packageID]int)
	done := make(map[packageID]bool)
	var stack, order []packageID

	var visit func(packageID) error
	visit = func(id packageID) error {
		if done[id] {
			return nil
		}
		if start, visiting := active[id]; visiting {
			var cycle []string
			for _, entry := range stack[start:] {
				cycle = append(cycle, entry.String())
			}
			return fmt.Errorf("dependency cycle: %s -> %s", strings.Join(cycle, " -> "), id)
		}
		r, ok := catalog[id.Name]
		if !ok {
			if len(stack) != 0 {
				return fmt.Errorf("%s requires %s: missing recipe", stack[len(stack)-1], id)
			}
			return fmt.Errorf("missing recipe for requested package %q", id.Name)
		}

		active[id] = len(stack)
		stack = append(stack, id)
		for _, dep := range orderedPackages(r.dependencies) {
			if err := visit(dep); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		delete(active, id)
		done[id] = true
		order = append(order, id)
		return nil
	}

	roots := make([]packageID, 0, len(requested))
	for _, name := range requested {
		roots = append(roots, packageID{target, name})
	}
	for _, id := range orderedPackages(roots) {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	return order, nil
}

type taskID struct {
	Package packageID
	Step    string
}

// String returns the task identifier in role:package:step form.
func (id taskID) String() string { return id.Package.String() + ":" + id.Step }

type task struct {
	ID      taskID
	Version string
	Source  *source           `json:",omitempty"`
	Args    []string          `json:",omitempty"`
	Script  string            `json:",omitempty"`
	Env     map[string]string `json:",omitempty"`
	Tools   map[string]string `json:",omitempty"`
	Deps    []taskID          `json:"-"`
}

// expandTasks builds the package's task sequence and links its first build step to dependency installs.
func expandTasks(id packageID, r recipe, triple string) ([]task, error) {
	fetch := taskID{id, "fetch"}
	unpack := taskID{id, "unpack"}
	tasks := []task{
		{ID: fetch, Version: r.version, Source: &r.source},
		{ID: unpack, Version: r.version, Deps: []taskID{fetch}},
	}
	firstBuild := len(tasks)
	switch r.template.name {
	case "autotools":
		configure := []string{"./configure"}
		if id.Role == target {
			configure = append(configure, "--host="+triple)
		}
		configure = append(configure, r.template.configureArgs...)
		tasks = append(tasks,
			task{ID: taskID{id, "configure"}, Args: configure},
			task{ID: taskID{id, "build"}, Args: []string{"make"}},
			task{ID: taskID{id, "install"}, Args: []string{"make", "install"}},
		)
	case "script":
		tasks = append(tasks,
			task{ID: taskID{id, "build"}, Script: r.template.build},
			task{ID: taskID{id, "install"}, Script: r.template.install},
		)
	default:
		return nil, fmt.Errorf("package %q uses unknown template %q", id.Name, r.template.name)
	}
	for i := firstBuild; i < len(tasks); i++ {
		tasks[i].Version = r.version
		tasks[i].Env = r.env
		tasks[i].Tools = r.tools
		tasks[i].Deps = []taskID{tasks[i-1].ID}
	}
	for _, dep := range orderedPackages(r.dependencies) {
		tasks[firstBuild].Deps = append(tasks[firstBuild].Deps, taskID{dep, "install"})
	}
	return tasks, nil
}

const taskKeyVersion = 1

// taskKey hashes a task's declared inputs and resolved dependency keys.
// Only host tasks include the build host identity directly.
func taskKey(t task, triple, buildHost string, keys map[taskID]string) (string, error) {
	dependencies := make([]string, 0, len(t.Deps))
	for _, dep := range t.Deps {
		key, ok := keys[dep]
		if !ok {
			return "", fmt.Errorf("cannot key %s: dependency %s has no key", t.ID, dep)
		}
		dependencies = append(dependencies, key)
	}
	slices.Sort(dependencies)

	input := struct {
		Schema       int
		Task         task
		Target       string
		BuildHost    string   `json:",omitempty"`
		Dependencies []string `json:",omitempty"`
	}{Schema: taskKeyVersion, Task: t, Target: triple, Dependencies: dependencies}
	if t.ID.Package.Role == host {
		input.BuildHost = buildHost
	}
	data, err := json.Marshal(input)
	if err != nil {
		return "", fmt.Errorf("encode key inputs for %s: %w", t.ID, err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
