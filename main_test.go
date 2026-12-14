package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

type failingWriter struct{}

// Write rejects all output to simulate an unavailable stream.
func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("output unavailable")
}

// TestHelpWriteFailure checks that unwritable help streams cause a nonzero exit.
func TestHelpWriteFailure(t *testing.T) {
	var diagnostics bytes.Buffer
	if code := run([]string{"--help"}, failingWriter{}, &diagnostics); code == 0 ||
		!strings.Contains(diagnostics.String(), "write help: output unavailable") {
		t.Fatalf("expected a help write failure, got %d: %s", code, &diagnostics)
	}
	if code := run([]string{"fetch", "--help"}, io.Discard, failingWriter{}); code == 0 {
		t.Fatal("expected fetch help to fail when stderr cannot be written")
	}
}

// TestPlanExample checks the example graph and verifies identical output for equivalent package selections.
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

// TestPlanErrors checks that invalid inputs produce diagnostics instead of partial plans.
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

// TestPlanDoesNotExecute checks that planning neither fetches sources nor runs recipe commands.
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

// fetchRecipe builds an HCL fixture whose commands would leave a marker if accidentally executed.
func fetchRecipe(name, sourceURL, digest, dependencies string) string {
	return fmt.Sprintf(`package %q {
  version = "1.0"
  source {
    url    = %q
    sha256 = %q
  }
  %s
  template "script" {
    build   = "echo build > \"$FETCH_TEST_MARKER\""
    install = "echo install > \"$FETCH_TEST_MARKER\""
  }
}
`, name, sourceURL, digest, dependencies)
}

// TestFetchCLI checks recursive fetching, checksum deduplication, and reuse without network access.
func TestFetchCLI(t *testing.T) {
	const helper, runtime = "helper source", "runtime source"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var contents string
		switch r.URL.Path {
		case "/helper":
			contents = helper
		case "/runtime":
			contents = runtime
		default:
			http.NotFound(w, r)
			return
		}
		if _, err := io.WriteString(w, contents); err != nil {
			t.Errorf("write test response: %v", err)
		}
	}))
	defer server.Close()

	recipes, cache := t.TempDir(), t.TempDir()
	marker := filepath.Join(recipes, "command-ran")
	t.Setenv("FETCH_TEST_MARKER", marker)
	helperDigest := fmt.Sprintf("%x", sha256.Sum256([]byte(helper)))
	runtimeDigest := fmt.Sprintf("%x", sha256.Sum256([]byte(runtime)))
	writeConfig(t, recipes, "recipes.hcl",
		fetchRecipe("demo", server.URL+"/duplicate", helperDigest, `dependency "target" "runtime" {}`)+
			fetchRecipe("runtime", server.URL+"/runtime", runtimeDigest, `dependency "host" "helper" {}
  dependency "target" "helper" {}`)+
			fetchRecipe("helper", server.URL+"/helper", helperDigest, "")+
			fetchRecipe("unrelated", server.URL+"/unrelated", strings.Repeat("0", 64), ""))

	args := []string{"fetch", "--machine", "examples/board.hcl", "--recipes", recipes, "--cache", cache, "demo"}
	helperPath := filepath.Join(cache, "sha256", helperDigest)
	runtimePath := filepath.Join(cache, "sha256", runtimeDigest)
	want := fmt.Sprintf("sha256=%s path=%q\nsha256=%s path=%q\n", helperDigest, helperPath, runtimeDigest, runtimePath)
	for _, state := range []string{"cold", "warm"} {
		t.Run(state, func(t *testing.T) {
			var out, diagnostics bytes.Buffer
			if code := run(args, &out, &diagnostics); code != 0 || diagnostics.Len() != 0 || out.String() != want {
				t.Fatalf("fetch returned %d, stdout=%q, stderr=%q; want %q", code, &out, &diagnostics, want)
			}
			if got := requests.Load(); got != 2 {
				t.Fatalf("expected two total requests (no warm downloads), got %d", got)
			}
		})
	}
	for path, want := range map[string]string{helperPath: helper, runtimePath: runtime} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Errorf("cache file %s = %q, %v; want raw source bytes", path, data, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(cache, "sha256"))
	if err != nil || len(entries) != 2 {
		t.Errorf("expected only two source blobs in cache, got %v, %v", entries, err)
	}
	if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no recipe command side effect, stat returned %v", err)
	}
}

// TestFetchCLIErrors checks that failed requests and invalid graphs report errors without exposing URL secrets.
func TestFetchCLIErrors(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Location", "https://redirect-user:redirect-password@localhost/%zz?token=redirect-token")
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()
	srcURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	srcURL.User = url.UserPassword("source-user", "source-password")
	srcURL.RawQuery = "token=source-token"

	for _, tt := range []struct {
		name, dependencies, diagnostic string
		requests                       int32
	}{
		{"missing dependency", `dependency "host" "absent" {}`, "requires host:absent: missing recipe", 0},
		{"HTTP failure", "", "fetch target:demo: request source", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recipes := t.TempDir()
			writeConfig(t, recipes, "demo.hcl", fetchRecipe("demo", srcURL.String(), strings.Repeat("0", 64), tt.dependencies))
			cache := filepath.Join(t.TempDir(), "source-cache")
			before := requests.Load()
			var out, diagnostics bytes.Buffer
			code := run([]string{"fetch", "--machine", "examples/board.hcl", "--recipes", recipes, "--cache", cache, "demo"}, &out, &diagnostics)
			if code == 0 || out.Len() != 0 || !strings.Contains(diagnostics.String(), tt.diagnostic) {
				t.Fatalf("expected failure with diagnostic %q and no output, got %d, stdout=%q, stderr=%q", tt.diagnostic, code, &out, &diagnostics)
			}
			for _, secret := range []string{"source-user", "source-password", "source-token", "redirect-user", "redirect-password", "redirect-token"} {
				if strings.Contains(diagnostics.String(), secret) {
					t.Errorf("diagnostic exposed URL credentials or query values: %q", &diagnostics)
					break
				}
			}
			if got := requests.Load() - before; got != tt.requests {
				t.Errorf("got %d requests, want %d", got, tt.requests)
			}
			if _, err := os.Lstat(cache); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("failed fetch created a cache: %v", err)
			}
		})
	}
}
