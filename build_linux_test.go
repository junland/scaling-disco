package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// buildRecipeConfig describes a local script fixture through the real HCL interface.
func buildRecipeConfig(name, sourceURL, digest, dependencies, build, install string) string {
	return fmt.Sprintf(`package %q {
  version = "1.0"
  source {
    url    = %q
    sha256 = %q
  }
  %s
  template "script" {
    build   = %q
    install = %q
  }
}
`, name, sourceURL, digest, dependencies, build, install)
}

// TestBuildCLI verifies an offline native build with a transitive host tool through the CLI.
func TestBuildCLI(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("native compiler unavailable:", err)
	}
	output, err := exec.Command(cc, "-dumpmachine").Output()
	if err != nil {
		t.Fatal(err)
	}
	triple := strings.TrimSpace(string(output))
	machine := writeConfig(t, t.TempDir(), "native.hcl", fmt.Sprintf("target = %q\n", triple))
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()

	cache, recipes, outDir := t.TempDir(), t.TempDir(), t.TempDir()
	helper := seedBuildArchive(t, cache, archiveFixtureEntry{tar.Header{Name: "release/tool.c"}, `#include <stdio.h>
int main(void) {
    puts("#define FIXTURE_MESSAGE \"from a transitive host tool\"");
    return 0;
}
`})
	bridge := seedBuildArchive(t, cache, archiveFixtureEntry{tar.Header{Name: "source"}, "bridge"})
	app := seedBuildArchive(t, cache, archiveFixtureEntry{tar.Header{Name: "main.c"}, `#include <stdio.h>
#include "message.h"
int main(void) {
    puts(FIXTURE_MESSAGE);
    return 0;
}
`})
	writeConfig(t, recipes, "recipes.hcl",
		buildRecipeConfig("helper", server.URL+"/helper", helper, "",
			`set -eu; test ! -e fixture-helper; "$CC" -o fixture-helper tool.c`,
			`set -eu; mkdir -p "$DESTDIR/bin"; cp fixture-helper "$DESTDIR/bin/fixture-helper"`)+
			buildRecipeConfig("bridge", server.URL+"/bridge", bridge, `dependency "host" "helper" {}`,
				`fixture-helper > message.h`, `cp message.h "$DESTDIR/message.h"`)+
			buildRecipeConfig("app", server.URL+"/app", app, `dependency "target" "bridge" {}
  dependency "target" "helper" {}`, `set -eu
case "$(command -v fixture-helper)" in
    */stage/host/helper/bin/fixture-helper) ;;
    *) exit 3 ;;
esac
fixture-helper > message.h
"$CC" -o app main.c
`, `cp app "$DESTDIR/app"`))

	common := []string{"--machine", machine, "--recipes", recipes}
	planArgs := append([]string{"plan"}, append(common, "app")...)
	fetchArgs := append([]string{"fetch"}, append(common, "--cache", cache, "app")...)
	buildArgs := append([]string{"build"}, append(common, "--cache", cache, "--out", outDir, "--allow-unsandboxed", "app")...)
	runCLI := func(args []string) string {
		t.Helper()
		var out, diagnostics bytes.Buffer
		if code := run(args, &out, &diagnostics); code != 0 {
			t.Fatalf("%s exited %d: %s", args[0], code, &diagnostics)
		}
		return out.String()
	}
	planBefore, fetchBefore := runCLI(planArgs), runCLI(fetchArgs)
	result := runCLI(buildArgs)
	runs, err := os.ReadDir(outDir)
	if err != nil || len(runs) != 1 {
		t.Fatalf("want one build run, got %v, %v", runs, err)
	}
	stage := filepath.Join(outDir, runs[0].Name(), "stage")
	want := fmt.Sprintf("host:helper path=%q\ntarget:bridge path=%q\ntarget:helper path=%q\ntarget:app path=%q\n",
		filepath.Join(stage, "host", "helper"), filepath.Join(stage, "target", "bridge"),
		filepath.Join(stage, "target", "helper"), filepath.Join(stage, "target", "app"))
	if result != want {
		t.Errorf("staged output = %q, want %q", result, want)
	}
	program := filepath.Join(stage, "target", "app", "app")
	if data, err := exec.Command(program).CombinedOutput(); err != nil || string(data) != "from a transitive host tool\n" {
		t.Fatalf("staged binary = %q, %v", data, err)
	}
	if runCLI(planArgs) != planBefore || runCLI(fetchArgs) != fetchBefore {
		t.Fatal("build changed plan or fetch results")
	}

	missing := filepath.Join(cache, "sha256", app)
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	var missingOut, diagnostics bytes.Buffer
	if code := run(buildArgs, &missingOut, &diagnostics); code == 0 || missingOut.Len() != 0 ||
		!strings.Contains(diagnostics.String(), "is missing; run fetch first") {
		t.Fatalf("missing source build exited %d, stdout=%q, stderr=%q", code, &missingOut, &diagnostics)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("build repopulated missing input: %v", err)
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("locally cached and missing-source builds made %d source requests", got)
	}
}

// seedBuildArchive writes a verified fixture into the digest cache.
func seedBuildArchive(t *testing.T, cache string, entries ...archiveFixtureEntry) string {
	t.Helper()
	return seedBuildBytes(t, cache, gzipFixture(t, tarFixture(t, entries...)))
}

// seedBuildBytes writes arbitrary source bytes into the digest cache.
func seedBuildBytes(t *testing.T, cache string, payload []byte) string {
	t.Helper()
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	dir := filepath.Join(cache, "sha256")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, dir, digest, string(payload))
	return digest
}

// TestBuildNativeTemplates exercises literal scripts, configure argv, and make staging.
func TestBuildNativeTemplates(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("native compiler unavailable:", err)
	}
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make unavailable:", err)
	}
	t.Setenv("UNDECLARED_BUILD_TEST", "must not leak")
	const triple = "x86_64-linux-gnu"
	cache := t.TempDir()
	hostSource := seedBuildArchive(t, cache, archiveFixtureEntry{tar.Header{Name: "release/fixture-tool", Mode: 0o755}, "#!/bin/sh\nprintf '%s\\n' from-host\n"})
	targetSource := seedBuildArchive(t, cache,
		archiveFixtureEntry{tar.Header{Name: "configure", Mode: 0o755}, `#!/bin/sh
set -eu
test "$#" = 2
test "$1" = "--host=x86_64-linux-gnu"
test "$2" = "--with-label=two words;literal"
printf 'configuring\n'
fixture-tool > result
`},
		archiveFixtureEntry{tar.Header{Name: "Makefile", Mode: 0o644}, `DESTDIR = invalid
all:
	test -s result
install:
	test "$(DESTDIR)" != invalid
	mkdir -p "$(DESTDIR)/usr/share"
	cp result "$(DESTDIR)/usr/share/result"
`},
	)
	helper, app := packageID{host, "helper"}, packageID{target, "app"}
	selection := packageSelection{
		machine: machine{Target: triple},
		order:   []packageID{helper, app},
		catalog: map[string]recipe{
			helper.Name: {
				source: source{SHA256: hostSource},
				template: buildTemplate{name: "script", build: `set -eu
test "$DECLARED" = 'literal value'
test -z "${UNDECLARED_BUILD_TEST+x}"
test -x "$CC"
test -d "$HOME"
test -d "$TMPDIR"
test -x ./fixture-tool
`, install: `set -eu
mkdir -p "$DESTDIR/usr/bin"
cp fixture-tool "$DESTDIR/usr/bin/fixture-tool"
`},
				env: map[string]string{
					"DECLARED": "literal value",
					"DESTDIR":  "invalid", "CC": "invalid", "HOME": "invalid", "TMPDIR": "invalid", "PATH": "invalid",
				},
			},
			app.Name: {
				source:       source{SHA256: targetSource},
				dependencies: []packageID{helper},
				template:     buildTemplate{name: "autotools", configureArgs: []string{"--with-label=two words;literal"}},
			},
		},
	}
	outDir := filepath.Join(t.TempDir(), "output with spaces")
	var out, logs bytes.Buffer
	if err := buildNative(context.Background(), &out, &logs, selection, cc, cache, outDir); err != nil {
		t.Fatalf("build failed: %v\n%s", err, &logs)
	}
	runs, err := os.ReadDir(outDir)
	if err != nil || len(runs) != 1 {
		t.Fatalf("want one build run, got %v, %v", runs, err)
	}
	runDir := filepath.Join(outDir, runs[0].Name())
	hostStage, targetStage := buildRoleDir(runDir, "stage", helper), buildRoleDir(runDir, "stage", app)
	if want := fmt.Sprintf("host:helper path=%q\ntarget:app path=%q\n", hostStage, targetStage); out.String() != want {
		t.Errorf("stdout = %q, want %q", &out, want)
	}
	if !strings.Contains(logs.String(), "configuring") {
		t.Errorf("stderr did not receive recipe output: %q", &logs)
	}
	if body, err := os.ReadFile(filepath.Join(targetStage, "usr", "share", "result")); err != nil || string(body) != "from-host\n" {
		t.Fatalf("staged result = %q, %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(hostStage, "usr", "bin", "fixture-tool")); err != nil {
		t.Fatalf("host tool not staged: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runDir, "archives")); !os.IsNotExist(err) {
		t.Fatalf("private archives were retained after extraction: %v", err)
	}
}

// TestBuildNativeStopsOnFailure verifies cleanup and that later steps do not run.
func TestBuildNativeStopsOnFailure(t *testing.T) {
	for _, tt := range []struct {
		name, script, diagnostic string
	}{
		{"failed", `printf 'partial' > "$DESTDIR/file"; exit 7`, "target:first:build: exit status 7"},
		{"read-only output", `mkdir -p "$DESTDIR/lock/nested"; touch "$DESTDIR/lock/nested/file"; chmod 0555 "$DESTDIR/lock/nested" "$DESTDIR/lock"; chmod 0000 "$DESTDIR"; exit 7`, "target:first:build: exit status 7"},
		{"canceled", `sleep 10 & printf '%s\n' "$!"; wait`, "target:first:build:"},
		{"invalid archive", `printf 'ran build' > "$MARKER"`, "unpack target:second"},
		{"empty gzip archive", `printf 'ran build' > "$MARKER"`, "unpack target:second"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cache := t.TempDir()
			valid := seedBuildArchive(t, cache, archiveFixtureEntry{tar.Header{Name: "source"}, "verified"})
			secondDigest := valid
			if tt.name == "invalid archive" {
				secondDigest = seedBuildArchive(t, cache, archiveFixtureEntry{header: tar.Header{
					Name: "link", Typeflag: tar.TypeSymlink, Linkname: "source",
				}})
			} else if tt.name == "empty gzip archive" {
				secondDigest = seedBuildBytes(t, cache, gzipFixture(t, nil))
			}
			outDir := t.TempDir()
			prior := filepath.Join(outDir, "build-prior")
			if err := os.Mkdir(prior, 0o700); err != nil {
				t.Fatal(err)
			}
			sentinel := writeConfig(t, prior, "keep", "previous run")
			marker := filepath.Join(t.TempDir(), "step-ran")
			const mark = `printf 'ran later step' > "$MARKER"`
			selection := packageSelection{
				order: []packageID{{target, "first"}, {target, "second"}},
				catalog: map[string]recipe{
					"first": {
						source:   source{SHA256: valid},
						env:      map[string]string{"MARKER": marker},
						template: buildTemplate{name: "script", build: tt.script, install: mark},
					},
					"second": {
						source:   source{SHA256: secondDigest},
						env:      map[string]string{"MARKER": marker},
						template: buildTemplate{name: "script", build: mark, install: mark},
					},
				},
			}
			var out, diagnostics bytes.Buffer
			cancelLog := buildCancelLog{cancel: cancel}
			var logs io.Writer = &diagnostics
			if tt.name == "canceled" {
				logs = &cancelLog
			}
			err := buildNative(ctx, &out, logs, selection, "/unused-cc", cache, outDir)
			if err == nil || !strings.Contains(err.Error(), tt.diagnostic) || out.Len() != 0 {
				t.Fatalf("want failure %q and no result, got %v, stdout=%q", tt.diagnostic, err, &out)
			}
			if strings.Contains(err.Error(), "clean up build run") {
				t.Fatalf("failed build left unremovable files: %v", err)
			}
			if tt.name == "canceled" {
				if !errors.Is(err, context.Canceled) || cancelLog.pid <= 0 {
					t.Fatalf("did not cancel a running process group: %v, log=%q", err, cancelLog.buf.String())
				}
				assertBuildChildStopped(t, cancelLog.pid)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Errorf("unexpected recipe step ran: %v", err)
			}
			dirs, err := os.ReadDir(outDir)
			if err != nil || len(dirs) != 1 || dirs[0].Name() != filepath.Base(prior) {
				t.Fatalf("cleanup did not leave exactly the prior run: %v, %v", dirs, err)
			}
			if data, err := os.ReadFile(sentinel); err != nil || string(data) != "previous run" {
				t.Errorf("prior run changed: %q, %v", data, err)
			}
			path := filepath.Join(cache, "sha256", valid)
			if valid, err := verifyCacheEntry(context.Background(), path); err != nil || !valid {
				t.Errorf("cached source changed: %t, %v", valid, err)
			}
		})
	}
}

// TestBuildRejectsColonOutputWithHostTools verifies PATH-safe output paths before creating output.
func TestBuildRejectsColonOutputWithHostTools(t *testing.T) {
	root := filepath.Join(t.TempDir(), "output:with-colon")
	selection := packageSelection{
		order: []packageID{{host, "helper"}, {target, "demo"}},
		catalog: map[string]recipe{
			"helper": {},
			"demo":   {dependencies: []packageID{{host, "helper"}}},
		},
	}
	err := buildNative(context.Background(), io.Discard, io.Discard, selection, "", "", root)
	if err == nil || !strings.Contains(err.Error(), "PATH separator") {
		t.Fatalf("expected PATH separator diagnostic, got %v", err)
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatalf("rejected output directory was created: %v", err)
	}
}

// TestNativeCompilerCancellation verifies that canceling compiler detection kills its child process.
func TestNativeCompilerCancellation(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	cc := filepath.Join(dir, "cc")
	script := fmt.Sprintf("#!/bin/sh\n/bin/sleep 10 &\necho $! > %q\nwait\n", pidFile)
	if err := os.WriteFile(cc, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := nativeCompiler(ctx, "x86_64-linux-gnu")
		done <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		pidBytes, err := os.ReadFile(pidFile)
		if err == nil {
			pid, parseErr := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
			if parseErr != nil {
				t.Fatal(parseErr)
			}
			start := time.Now()
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("compiler probe returned %v after cancellation", err)
				}
				if time.Since(start) >= time.Second {
					t.Fatalf("compiler cancellation took %s", time.Since(start))
				}
				assertBuildChildStopped(t, pid)
				return
			case <-time.After(time.Second):
				t.Fatal("compiler probe did not stop promptly")
			}
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("compiler wrapper did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type buildCancelLog struct {
	buf    bytes.Buffer
	cancel context.CancelFunc
	pid    int
}

// Write cancels the build once the recipe reports its background child's PID.
func (l *buildCancelLog) Write(p []byte) (int, error) {
	n, err := l.buf.Write(p)
	if line, _, ready := strings.Cut(l.buf.String(), "\n"); l.pid == 0 && ready {
		pid, parseErr := strconv.Atoi(line)
		if parseErr != nil {
			return n, parseErr
		}
		l.pid = pid
		l.cancel()
	}
	return n, err
}

// assertBuildChildStopped checks that a canceled command's child is no longer executing.
func assertBuildChildStopped(t *testing.T, pid int) {
	t.Helper()
	stat := fmt.Sprintf("/proc/%d/stat", pid)
	deadline := time.Now().Add(time.Second)
	for {
		data, err := os.ReadFile(stat)
		if os.IsNotExist(err) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, state, ok := strings.Cut(string(data), ") "); ok && strings.HasPrefix(state, "Z ") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("recipe child %d still running after cancellation: %s", pid, data)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestPrepareBuildArchives verifies local inputs without changing the source cache.
func TestPrepareBuildArchives(t *testing.T) {
	const content = "source bytes"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
	selection := packageSelection{
		catalog: map[string]recipe{"demo": {source: source{SHA256: digest}}},
		order:   []packageID{{host, "demo"}, {target, "demo"}},
	}
	for _, tt := range []struct {
		name, diagnostic string
	}{
		{"missing", "is missing; run fetch first"},
		{"corrupt", "failed SHA-256 verification"},
		{"directory", "is not a regular file"},
		{"symlink", "is not a regular file"},
		{"valid", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cache := t.TempDir()
			dir := filepath.Join(cache, "sha256")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, digest)
			switch tt.name {
			case "corrupt":
				writeConfig(t, dir, digest, "corrupt")
			case "directory":
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				source := writeConfig(t, cache, "source", content)
				if err := os.Symlink(source, path); err != nil {
					t.Fatal(err)
				}
			case "valid":
				writeConfig(t, dir, digest, content)
			}
			before, beforeErr := os.Lstat(path)
			archives := filepath.Join(t.TempDir(), "archives")
			err := prepareBuildArchives(context.Background(), selection, cache, archives)
			if tt.diagnostic != "" {
				if err == nil || !strings.Contains(err.Error(), "host:demo") || !strings.Contains(err.Error(), tt.diagnostic) {
					t.Fatalf("want source diagnostic %q, got %v", tt.diagnostic, err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				copied := filepath.Join(archives, digest)
				info, err := os.Stat(copied)
				if err != nil {
					t.Fatal(err)
				}
				if os.SameFile(before, info) || info.Mode().Perm()&0o077 != 0 {
					t.Fatalf("archive copy is not private: %v", info.Mode())
				}
				body, err := os.ReadFile(copied)
				if err != nil || string(body) != content {
					t.Fatalf("copied archive = %q, %v", body, err)
				}
			}
			after, afterErr := os.Lstat(path)
			if tt.name == "missing" {
				if !os.IsNotExist(beforeErr) || !os.IsNotExist(afterErr) {
					t.Fatalf("missing source was published: %v -> %v", beforeErr, afterErr)
				}
			} else if beforeErr != nil || afterErr != nil || !os.SameFile(before, after) ||
				before.Mode() != after.Mode() || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
				t.Fatalf("cache entry was modified: %v (%v) -> %v (%v)", before, beforeErr, after, afterErr)
			}
		})
	}
}
