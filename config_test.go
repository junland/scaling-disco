package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const demoRecipe = `package "demo" {
  version = "1.0"
  source {
    url    = "https://example.invalid/demo.tar.gz"
    sha256 = "0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF"
  }
  dependency "host" "builder" {}
  template "autotools" {
    configure_args = machine.features.tls ? ["--with-tls"] : []
  }
}`

// writeConfig writes a test fixture and returns its path, failing the test on a write error.
func writeConfig(t *testing.T, dir, name, contents string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestLoadConfig checks that the machine drives recipe expressions and that source checksums are normalized.
func TestLoadConfig(t *testing.T) {
	path := writeConfig(t, t.TempDir(), "board.hcl", "target = \"aarch64-linux-musl\"\nfeatures = { tls = true }\n")
	m, err := loadMachine(path)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeConfig(t, dir, "demo.hcl", demoRecipe)
	catalog, err := loadCatalog(dir, m)
	if err != nil {
		t.Fatal(err)
	}
	r := catalog["demo"]
	if m.Target != "aarch64-linux-musl" || len(r.dependencies) != 1 || r.dependencies[0] != (packageID{host, "builder"}) {
		t.Fatalf("unexpected decoded machine or dependencies: %+v, %+v", m, r.dependencies)
	}
	if args := r.template.configureArgs; len(args) != 1 || args[0] != "--with-tls" || r.source.SHA256 != strings.ToLower(r.source.SHA256) {
		t.Fatalf("unexpected evaluated template or checksum: %+v, %s", args, r.source.SHA256)
	}
}

// TestInvalidCatalog checks that malformed or invalid recipes are rejected with source locations.
func TestInvalidCatalog(t *testing.T) {
	for _, tt := range []struct {
		name, input, diagnostic string
	}{
		{"syntax", `package "demo" {`, "Unclosed configuration block"},
		{"schema", strings.Replace(demoRecipe, `version = "1.0"`, "version = \"1.0\"\n  extra = true", 1), `An argument named "extra" is not expected`},
		{"role", strings.Replace(demoRecipe, `"host"`, `"native"`, 1), `invalid role "native"`},
		{"checksum", strings.Replace(demoRecipe, strings.Repeat("0123456789ABCDEF", 4), "1234", 1), "SHA-256 must be 64 hex digits"},
		{"unresolved", strings.Replace(demoRecipe, ".tls", ".missing", 1), "Unsupported attribute"},
		{"template", strings.Replace(demoRecipe, `"autotools"`, `"unknown"`, 1), `package "demo" uses unknown template "unknown"`},
		{"duplicate", demoRecipe + "\n" + demoRecipe, `duplicate recipe for "demo"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeConfig(t, dir, "demo.hcl", tt.input)
			m := machine{Target: "aarch64-linux-musl", Features: map[string]bool{"tls": true}}
			_, err := loadCatalog(dir, m)
			if err == nil || !strings.Contains(err.Error(), "demo.hcl:") || !strings.Contains(err.Error(), tt.diagnostic) {
				t.Fatalf("expected file and %q diagnostic, got %v", tt.diagnostic, err)
			}
		})
	}
}

// TestInvalidMachine checks that an invalid target triple is reported at its declaration.
func TestInvalidMachine(t *testing.T) {
	path := writeConfig(t, t.TempDir(), "board.hcl", `target = "aarch64"`)
	_, err := loadMachine(path)
	if err == nil || !strings.Contains(err.Error(), "board.hcl:1,") || !strings.Contains(err.Error(), "invalid target triple") {
		t.Fatalf("expected ranged target diagnostic, got %v", err)
	}
}

// TestLoadDocumentedExample checks that the README's machine and catalog load the demo package.
func TestLoadDocumentedExample(t *testing.T) {
	m, err := loadMachine("examples/board.hcl")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := loadCatalog("examples/recipes", m)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := catalog["demo"]; !ok {
		t.Fatal("documented package demo is not in the catalog")
	}
}
