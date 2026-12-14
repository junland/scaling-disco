package main

import (
	"slices"
	"strings"
	"testing"
)

// TestResolvePackages checks dependency ordering, deduplication, and separation of host and target builds.
func TestResolvePackages(t *testing.T) {
	hostHelper := packageID{host, "helper"}
	targetHelper := packageID{target, "helper"}
	runtime := packageID{target, "runtime"}
	catalog := map[string]recipe{
		"demo":    {dependencies: []packageID{runtime, hostHelper}},
		"runtime": {dependencies: []packageID{targetHelper}},
		"helper":  {},
	}
	want := []packageID{hostHelper, targetHelper, runtime, {target, "demo"}}
	for _, roots := range [][]string{{"runtime", "demo"}, {"demo", "runtime", "demo"}} {
		got, err := resolvePackages(catalog, roots)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("resolvePackages(%v) = %v, %v; want %v", roots, got, err, want)
		}
	}
}

// TestResolveErrors checks that cycles and missing dependencies are reported without a partial order.
func TestResolveErrors(t *testing.T) {
	for _, tt := range []struct {
		name, diagnostic string
		catalog          map[string]recipe
	}{
		{"missing recipe", "target:demo requires host:helper: missing recipe", map[string]recipe{
			"demo": {dependencies: []packageID{{host, "helper"}}},
		}},
		{"cycle", "target:demo -> host:helper -> target:demo", map[string]recipe{
			"demo":   {dependencies: []packageID{{host, "helper"}}},
			"helper": {dependencies: []packageID{{target, "demo"}}},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolvePackages(tt.catalog, []string{"demo"})
			if err == nil || !strings.Contains(err.Error(), tt.diagnostic) || got != nil {
				t.Fatalf("expected no order and %q diagnostic, got %v, %v", tt.diagnostic, got, err)
			}
		})
	}
}

// TestExpandTasks checks task sequences for built-in templates and rejection of unknown templates.
func TestExpandTasks(t *testing.T) {
	id := packageID{target, "demo"}
	dep := packageID{host, "helper"}
	r := recipe{
		dependencies: []packageID{dep, dep},
		template:     buildTemplate{name: "autotools", configureArgs: []string{"--with-tls"}},
	}
	tasks, err := expandTasks(id, r, "aarch64-linux-musl")
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, step := range tasks {
		steps = append(steps, step.ID.Step)
	}
	if !slices.Equal(steps, []string{"fetch", "unpack", "configure", "build", "install"}) {
		t.Fatalf("unexpected autotools tasks: %v", steps)
	}
	if configure := tasks[2]; !slices.Equal(configure.Deps, []taskID{{id, "unpack"}, {dep, "install"}}) ||
		!slices.Equal(configure.Args, []string{"./configure", "--host=aarch64-linux-musl", "--with-tls"}) {
		t.Fatalf("unexpected configure task: %+v", configure)
	}

	r.template = buildTemplate{name: "script", build: "make lib", install: "make install"}
	tasks, err = expandTasks(id, r, "aarch64-linux-musl")
	if err != nil || len(tasks) != 4 || tasks[2].Script != "make lib" || tasks[3].Script != "make install" ||
		!slices.Equal(tasks[3].Deps, []taskID{{id, "build"}}) {
		t.Fatalf("unexpected script tasks: %+v, %v", tasks, err)
	}

	r.template.name = "unknown"
	tasks, err = expandTasks(id, r, "aarch64-linux-musl")
	if err == nil || !strings.Contains(err.Error(), `package "demo" uses unknown template "unknown"`) || tasks != nil {
		t.Fatalf("expected no tasks and an unknown-template diagnostic, got %v, %v", tasks, err)
	}
}

// keyFor computes a task key and fails the test if any required input is missing.
func keyFor(t *testing.T, step task, triple, buildHost string, keys map[taskID]string) string {
	t.Helper()
	key, err := taskKey(step, triple, buildHost, keys)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// TestTaskKeyEquivalentInputs checks that input ordering and undeclared environment values do not change a target key.
func TestTaskKeyEquivalentInputs(t *testing.T) {
	a, b := taskID{packageID{host, "a"}, "install"}, taskID{packageID{target, "b"}, "install"}
	keys := map[taskID]string{a: "key-a", b: "key-b"}
	step := task{
		ID: taskID{packageID{target, "demo"}, "build"}, Env: map[string]string{"ONE": "1", "TWO": "2"},
		Deps: []taskID{a, b},
	}
	t.Setenv("UNDECLARED_FOR_PLAN", "before")
	want := keyFor(t, step, "aarch64-linux-musl", "linux/amd64", keys)
	t.Setenv("UNDECLARED_FOR_PLAN", "after")
	step.Deps = []taskID{b, a}
	step.Env = map[string]string{"TWO": "2", "ONE": "1"}
	step.Tools = map[string]string{}
	if got := keyFor(t, step, "aarch64-linux-musl", "linux/arm64", keys); got != want {
		t.Fatalf("equivalent target inputs changed the key: %s != %s", got, want)
	}
}

// TestTaskKeyInvalidation checks that changed inputs invalidate affected tasks and their dependents.
func TestTaskKeyInvalidation(t *testing.T) {
	type inputs struct {
		fetch, build     task
		triple, platform string
	}
	fixture := func() inputs {
		id := packageID{host, "helper"}
		return inputs{
			fetch:  task{ID: taskID{id, "fetch"}, Source: &source{URL: "https://example.invalid/helper.tar.gz", SHA256: strings.Repeat("a", 64)}},
			build:  task{ID: taskID{id, "build"}, Script: "make", Env: map[string]string{"LC_ALL": "C"}, Tools: map[string]string{"make": "4.4"}},
			triple: "aarch64-linux-musl", platform: "linux/amd64",
		}
	}
	chain := func(t *testing.T, in inputs) (string, string, string) {
		t.Helper()
		fetchKey := keyFor(t, in.fetch, in.triple, in.platform, nil)
		in.build.Deps = []taskID{in.fetch.ID}
		buildKey := keyFor(t, in.build, in.triple, in.platform, map[taskID]string{in.fetch.ID: fetchKey})
		dependent := task{ID: taskID{packageID{target, "demo"}, "configure"}, Deps: []taskID{in.build.ID}}
		return fetchKey, buildKey, keyFor(t, dependent, in.triple, in.platform, map[taskID]string{in.build.ID: buildKey})
	}
	beforeFetch, beforeBuild, beforeDependent := chain(t, fixture())
	for _, tt := range []struct {
		name        string
		changeFetch bool
		change      func(*inputs)
	}{
		{"source checksum", true, func(in *inputs) { in.fetch.Source.SHA256 = strings.Repeat("b", 64) }},
		{"command", false, func(in *inputs) { in.build.Script = "make all" }},
		{"declared environment", false, func(in *inputs) { in.build.Env["LC_ALL"] = "C.UTF-8" }},
		{"declared tool", false, func(in *inputs) { in.build.Tools["make"] = "4.3" }},
		{"target", true, func(in *inputs) { in.triple = "x86_64-linux-musl" }},
		{"build host", true, func(in *inputs) { in.platform = "linux/arm64" }},
		{"role", true, func(in *inputs) { in.fetch.ID.Package.Role, in.build.ID.Package.Role = target, target }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := fixture()
			tt.change(&in)
			fetchKey, buildKey, dependentKey := chain(t, in)
			if (fetchKey != beforeFetch) != tt.changeFetch || buildKey == beforeBuild || dependentKey == beforeDependent {
				t.Fatal("key change did not invalidate exactly the affected tasks")
			}
		})
	}
}
