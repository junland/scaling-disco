package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPlanExample(t *testing.T) {
	args := []string{"plan", "--machine", "examples/board.hcl", "--recipes", "examples/recipes"}
	var out, diagnostics bytes.Buffer
	if code := run(append(args, "demo"), &out, &diagnostics); code != 0 || diagnostics.Len() != 0 {
		t.Fatalf("plan returned %d: %s", code, &diagnostics)
	}
	want := `host:helper:fetch deps=-
host:helper:unpack deps=host:helper:fetch
host:helper:build deps=host:helper:unpack
host:helper:install deps=host:helper:build
target:helper:fetch deps=-
target:helper:unpack deps=target:helper:fetch
target:helper:build deps=target:helper:unpack
target:helper:install deps=target:helper:build
target:runtime:fetch deps=-
target:runtime:unpack deps=target:runtime:fetch
target:runtime:configure deps=target:runtime:unpack,target:helper:install
target:runtime:build deps=target:runtime:configure
target:runtime:install deps=target:runtime:build
target:demo:fetch deps=-
target:demo:unpack deps=target:demo:fetch
target:demo:configure deps=target:demo:unpack,host:helper:install,target:runtime:install
target:demo:build deps=target:demo:configure
target:demo:install deps=target:demo:build
`
	keyPattern := regexp.MustCompile(` key=[0-9a-f]{64} `)
	keys := make(map[string]bool)
	for _, key := range keyPattern.FindAllString(out.String(), -1) {
		if keys[key] {
			t.Fatalf("duplicate task key %s", key)
		}
		keys[key] = true
	}
	if got := keyPattern.ReplaceAllString(out.String(), " "); got != want || len(keys) != 18 {
		t.Fatalf("unexpected dependency graph or keys:\n%s", &out)
	}

	var repeated bytes.Buffer
	if code := run(append(args, "runtime", "demo"), &repeated, &diagnostics); code != 0 || diagnostics.Len() != 0 {
		t.Fatalf("repeated plan returned %d: %s", code, &diagnostics)
	}
	if !bytes.Equal(out.Bytes(), repeated.Bytes()) {
		t.Fatalf("equivalent requests produced different plans:\n%s\n%s", &out, &repeated)
	}
}

func TestPlanErrors(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "broken.hcl", `package "broken" {`)
	for _, tt := range []struct {
		name, catalog, pkg, message string
	}{
		{"missing package", "examples/recipes", "absent", `missing recipe for requested package "absent"`},
		{"invalid HCL", dir, "broken", "broken.hcl:1,"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out, diagnostics bytes.Buffer
			code := run([]string{"plan", "--machine", "examples/board.hcl", "--recipes", tt.catalog, tt.pkg}, &out, &diagnostics)
			if code == 0 || out.Len() != 0 || !strings.Contains(diagnostics.String(), tt.message) {
				t.Fatalf("expected failure with diagnostic %q and no plan, got %d, stdout=%q, stderr=%q", tt.message, code, &out, &diagnostics)
			}
		})
	}
}

func TestPlanDoesNotExecute(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	dir := t.TempDir()
	marker := filepath.Join(dir, "command-ran")
	t.Setenv("PLAN_TEST_MARKER", marker)
	writeConfig(t, dir, "demo.hcl", fmt.Sprintf(`package "demo" {
  version = "1.0"
  source {
    url    = %q
    sha256 = %q
  }
  template "script" {
    build   = "echo build > \"$PLAN_TEST_MARKER\""
    install = "echo install > \"$PLAN_TEST_MARKER\""
  }
}`, server.URL+"/source.tar.gz", strings.Repeat("0", 64)))

	var out, diagnostics bytes.Buffer
	if code := run([]string{"plan", "--machine", "examples/board.hcl", "--recipes", dir, "demo"}, &out, &diagnostics); code != 0 {
		t.Fatalf("plan returned %d: %s", code, &diagnostics)
	}
	if count := requests.Load(); count != 0 {
		t.Fatalf("planning fetched the source (%d requests)", count)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no recipe command side effect, stat returned %v", err)
	}
}
