package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestBuildPreflight checks that invalid build requests fail before creating output.
func TestBuildPreflight(t *testing.T) {
	const digest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	machine := writeConfig(t, t.TempDir(), "native.hcl", `target = "x86_64-linux-gnu"`)
	recipes := t.TempDir()
	writeConfig(t, recipes, "demo.hcl",
		fetchRecipe("demo", "https://example.invalid/demo", digest, "")+
			fetchRecipe("broken", "https://example.invalid/broken", digest, `dependency "host" "missing" {}`))
	outDir := filepath.Join(t.TempDir(), "builds")
	t.Setenv("PATH", t.TempDir())

	for _, tt := range []struct {
		name       string
		args       []string
		diagnostic string
	}{
		{"missing consent", []string{"demo"}, "requires --allow-unsandboxed"},
		{"invalid graph", []string{"--allow-unsandboxed", "broken"}, "requires host:missing: missing recipe"},
		{"missing compiler", []string{"--allow-unsandboxed", "demo"}, "find native compiler cc on PATH"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			diagnostic := tt.diagnostic
			if runtime.GOOS != "linux" && tt.name == "missing compiler" {
				diagnostic = "build requires a native Linux host"
			}
			args := append([]string{"build", "--machine", machine, "--recipes", recipes,
				"--cache", t.TempDir(), "--out", outDir}, tt.args...)
			var out, diagnostics bytes.Buffer
			if code := run(args, &out, &diagnostics); code == 0 || out.Len() != 0 || !strings.Contains(diagnostics.String(), diagnostic) {
				t.Fatalf("expected failure with %q, got %d, stdout=%q, stderr=%q", diagnostic, code, &out, &diagnostics)
			}
			if _, err := os.Stat(outDir); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("preflight created output: %v", err)
			}
		})
	}
}

// TestCheckNativeTarget checks architecture, operating system, and ABI mismatches.
func TestCheckNativeTarget(t *testing.T) {
	for _, tt := range []struct {
		arch, compiler, target, diagnostic string
	}{
		{"amd64", "x86_64-linux-gnu", "x86_64-linux-gnu", ""},
		{"arm64", "aarch64-linux-musl", "aarch64-linux-musl", ""},
		{"amd64", "aarch64-linux-gnu", "aarch64-linux-gnu", "is not native"},
		{"amd64", "x86_64-w64-mingw32", "x86_64-w64-mingw32", "is not native"},
		{"amd64", "x86_64-linux-gnu", "x86_64-linux-musl", "does not match native compiler target"},
	} {
		err := checkNativeTarget(tt.arch, tt.compiler, tt.target)
		if tt.diagnostic == "" {
			if err != nil {
				t.Errorf("native compiler rejected: %v", err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tt.diagnostic) {
			t.Errorf("%s compiler %s for %s: got %v, want %q", tt.arch, tt.compiler, tt.target, err, tt.diagnostic)
		}
	}
}
