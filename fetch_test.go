package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestSelectSources checks that duplicate digests are skipped without changing dependency order.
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

// TestVerifyCacheEntry covers misses, valid blobs, and rejection of corrupt files and symlinks.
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
	if hit, err := verifyCacheEntry(context.Background(), path); hit || err != nil {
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
			hit, err := verifyCacheEntry(context.Background(), path)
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
	if hit, err := verifyCacheEntry(context.Background(), path); hit || err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("expected symlink to be rejected, got %t, %v", hit, err)
	}
	if link, err := os.Readlink(path); err != nil || link != file {
		t.Fatalf("lookup changed the link: %q, %v", link, err)
	}
}

type cancelAfterRead struct {
	cancel context.CancelFunc
	read   bool
}

// Read cancels the context after returning one chunk.
func (r *cancelAfterRead) Read(p []byte) (int, error) {
	if r.read {
		return 0, io.EOF
	}
	r.read = true
	n := copy(p, "verified source")
	r.cancel()
	return n, nil
}

// TestHashSourceCancellation checks cancellation during cache hashing.
func TestHashSourceCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	_, err := hashSource(ctx, &cancelAfterRead{cancel: cancel})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("hash continued after cancellation: %v", err)
	}
}

// TestDownloadSourceSizeLimit checks that oversized responses are never published.
func TestDownloadSourceSizeLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(w, "123456"); err != nil {
			t.Errorf("write test response: %v", err)
		}
	}))
	defer server.Close()
	cache := t.TempDir()
	path := filepath.Join(cache, "sha256", strings.Repeat("a", 64))
	err := downloadSource(context.Background(), server.Client(), server.URL, path, 5)
	if err == nil || !strings.Contains(err.Error(), "download limit") {
		t.Fatalf("expected size limit error, got %v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("oversized source was published: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary source was not cleaned: %v, %v", entries, err)
	}
}

// TestCacheSourceTransfers checks that encoded bytes are preserved and failed downloads leave no new files.
func TestCacheSourceTransfers(t *testing.T) {
	const contents = "complete source"
	var compressed bytes.Buffer
	compressor := gzip.NewWriter(&compressed)
	if _, err := io.WriteString(compressor, contents); err != nil {
		t.Fatal(err)
	}
	if err := compressor.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, body, encoding, diagnostic string
		status, length                   int
	}{
		{name: "verified", body: contents, status: http.StatusOK},
		{name: "raw encoding", body: compressed.String(), encoding: "gzip", status: http.StatusOK},
		{name: "HTTP error", status: http.StatusBadGateway, diagnostic: "HTTP status 502"},
		{name: "truncated", body: contents[:4], status: http.StatusOK, length: len(contents), diagnostic: "incomplete response"},
		{name: "checksum mismatch", body: "different source", status: http.StatusOK, diagnostic: "SHA-256 mismatch"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.length != 0 {
					w.Header().Set("Content-Length", fmt.Sprint(tt.length))
				}
				if tt.encoding != "" {
					w.Header().Set("Content-Encoding", tt.encoding)
				}
				w.WriteHeader(tt.status)
				if _, err := io.WriteString(w, tt.body); err != nil {
					t.Errorf("write test response: %v", err)
				}
			}))
			defer server.Close()
			client := newFetchClient()
			defer client.CloseIdleConnections()

			expected := contents
			if tt.encoding != "" {
				expected = tt.body
			}
			digest := fmt.Sprintf("%x", sha256.Sum256([]byte(expected)))
			cache := t.TempDir()
			dir := filepath.Join(cache, "sha256")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			const previous = "previously verified source"
			previousDigest := fmt.Sprintf("%x", sha256.Sum256([]byte(previous)))
			previousPath := writeConfig(t, dir, previousDigest, previous)

			path, err := cacheSource(context.Background(), client, cache, source{URL: server.URL, SHA256: digest})
			if tt.diagnostic == "" {
				if err != nil || path != filepath.Join(dir, digest) {
					t.Fatalf("cacheSource = %q, %v", path, err)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != expected {
					t.Fatalf("cached bytes = %q, %v", data, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.diagnostic) || path != "" {
				t.Fatalf("expected %q and no path; got %q, %v", tt.diagnostic, path, err)
			}

			if data, err := os.ReadFile(previousPath); err != nil || string(data) != previous {
				t.Fatalf("previous cache entry was affected: %q, %v", data, err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.Name() != previousDigest && (tt.diagnostic != "" || entry.Name() != digest) {
					t.Errorf("unexpected cache file %q", entry.Name())
				}
			}
		})
	}
}

type testRoundTripper func(*http.Request) (*http.Response, error)

// RoundTrip forwards the request to the test's transport function.
func (f testRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type failingResponseBody struct{ io.Reader }

// Close simulates a response body that fails to close after reading.
func (failingResponseBody) Close() error {
	return errors.New("failed to close response")
}

// TestCacheSourceResponseCloseFailure checks that a body close error prevents publication even if the bytes match.
func TestCacheSourceResponseCloseFailure(t *testing.T) {
	const contents = "verified source"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))
	client := &http.Client{Transport: testRoundTripper(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: failingResponseBody{strings.NewReader(contents)}}, nil
	})}
	cache := t.TempDir()
	path, err := cacheSource(context.Background(), client, cache, source{URL: "https://example.invalid", SHA256: digest})
	if path != "" || err == nil || !strings.Contains(err.Error(), "close source response") {
		t.Fatalf("expected a response close failure with no path, got %q, %v", path, err)
	}
	entries, err := os.ReadDir(filepath.Join(cache, "sha256"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed download left cache files: %v, %v", entries, err)
	}
}

// TestCacheSourcePublicationRace checks that a verified entry published by a competing download is not replaced.
func TestCacheSourcePublicationRace(t *testing.T) {
	const contents = "verified source"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))
	cache := t.TempDir()
	dir := filepath.Join(cache, "sha256")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, digest)
	winner := make(chan os.FileInfo, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			http.Error(w, "could not publish competing entry", http.StatusInternalServerError)
			return
		}
		info, err := os.Stat(path)
		if err != nil {
			http.Error(w, "could not stat competing entry", http.StatusInternalServerError)
			return
		}
		winner <- info
		if _, err := io.WriteString(w, contents); err != nil {
			t.Errorf("write test response: %v", err)
		}
	}))
	defer server.Close()
	client := newFetchClient()
	defer client.CloseIdleConnections()

	got, err := cacheSource(context.Background(), client, cache, source{URL: server.URL, SHA256: digest})
	if err != nil || got != path {
		t.Fatalf("expected the winning cache entry, got %q, %v", got, err)
	}
	info, err := os.Stat(path)
	if err != nil || !os.SameFile(info, <-winner) {
		t.Fatalf("competing cache entry was replaced: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected only the winning cache entry, got %v, %v", entries, err)
	}
}

// TestCacheSourceCancellation checks that a canceled request does not publish an entry.
func TestCacheSourceCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		cancel()
	}))
	defer server.Close()
	client := newFetchClient()
	defer client.CloseIdleConnections()
	cache := t.TempDir()
	digest := fmt.Sprintf("%x", sha256.Sum256(nil))
	path, err := cacheSource(ctx, client, cache, source{URL: server.URL, SHA256: digest})
	if path != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled fetch without a path, got %q, %v", path, err)
	}
	final, _ := cacheEntryPath(cache, digest)
	if _, err := os.Lstat(final); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled download published an entry: %v", err)
	}
}
