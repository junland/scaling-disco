package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSelectSources(t *testing.T) {
	helper := source{URL: "https://example.invalid/helper", SHA256: strings.Repeat("a", 64)}
	runtime := source{URL: "https://example.invalid/runtime", SHA256: strings.Repeat("b", 64)}
	catalog := map[string]recipe{
		"app": {
			source:       source{URL: "https://example.invalid/duplicate", SHA256: helper.SHA256},
			dependencies: []packageID{{target, "runtime"}},
		},
		"runtime": {source: runtime, dependencies: []packageID{{host, "helper"}, {target, "helper"}}},
		"helper":  {source: helper},
		"unused":  {source: source{URL: "https://example.invalid/unused", SHA256: strings.Repeat("c", 64)}},
	}
	order, err := resolvePackages(catalog, []string{"app"})
	if err != nil {
		t.Fatal(err)
	}
	got := selectSources(packageSelection{catalog: catalog, order: order})
	want := []packageSource{{pkg: packageID{host, "helper"}, source: helper}, {pkg: packageID{target, "runtime"}, source: runtime}}
	if !slices.Equal(got, want) {
		t.Fatalf("sources = %+v, want %+v", got, want)
	}
}

func TestVerifyCacheEntry(t *testing.T) {
	const contents = "verified source"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))
	cache := t.TempDir()
	path, err := cacheEntryPath(cache, strings.ToUpper(digest))
	if err != nil || path != filepath.Join(cache, "sha256", digest) {
		t.Fatalf("cache path = %q, %v", path, err)
	}
	if _, err := cacheEntryPath(cache, "../not-a-digest"); err == nil {
		t.Fatal("expected invalid digest to fail")
	}
	if hit, err := verifyCacheEntry(path); hit || err != nil {
		t.Fatalf("missing entry = %t, %v", hit, err)
	}
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, data, diagnostic string
	}{
		{"verified", contents, ""},
		{"corrupt", "different data", "failed SHA-256 verification"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			writeConfig(t, filepath.Dir(path), filepath.Base(path), tt.data)
			hit, err := verifyCacheEntry(path)
			if tt.diagnostic == "" {
				if !hit || err != nil {
					t.Fatalf("verified entry = %t, %v", hit, err)
				}
			} else if hit || err == nil || !strings.Contains(err.Error(), tt.diagnostic) || !strings.Contains(err.Error(), path) {
				t.Fatalf("expected cache error, got %t, %v", hit, err)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != tt.data {
				t.Fatalf("lookup changed the cache entry: %q, %v", data, err)
			}
		})
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	file := writeConfig(t, cache, "source", contents)
	if err := os.Symlink(file, path); err != nil {
		t.Fatal(err)
	}
	if hit, err := verifyCacheEntry(path); hit || err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("expected symlink to be rejected, got %t, %v", hit, err)
	}
	if link, err := os.Readlink(path); err != nil || link != file {
		t.Fatalf("lookup changed the link: %q, %v", link, err)
	}
}
