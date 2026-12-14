package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type archiveFixtureEntry struct {
	header tar.Header
	body   string
}

// tarFixture writes a tar fixture containing the supplied files and headers.
func tarFixture(t *testing.T, entries ...archiveFixtureEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, entry := range entries {
		entry.header.Size = int64(len(entry.body))
		if err := tw.WriteHeader(&entry.header); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// gzipFixture compresses the supplied bytes as a source archive.
func gzipFixture(t *testing.T, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestExtractBuildArchive checks the working directory and preserved executable bits.
func TestExtractBuildArchive(t *testing.T) {
	for _, prefix := range []string{"", "release/"} {
		t.Run(fmt.Sprintf("prefix=%q", prefix), func(t *testing.T) {
			raw := tarFixture(t,
				archiveFixtureEntry{tar.Header{Name: prefix + "configure", Mode: 0o7751}, "script"},
				archiveFixtureEntry{tar.Header{Name: prefix + "README", Mode: 0o664}, "docs"},
			)
			root := t.TempDir()
			archive := writeConfig(t, root, "archive", string(gzipFixture(t, raw)))
			dest := filepath.Join(root, "unpacked")
			work, err := extractBuildArchive(context.Background(), archive, dest)
			if err != nil || work != filepath.Join(dest, prefix) {
				t.Fatalf("working directory = %q, %v", work, err)
			}
			for name, mode := range map[string]os.FileMode{"configure": 0o711, "README": 0o600} {
				info, err := os.Stat(filepath.Join(work, name))
				if err != nil {
					t.Fatal(err)
				}
				if info.Mode() != mode {
					t.Errorf("%s mode = %v, want %v", name, info.Mode(), mode)
				}
			}
		})
	}
}

// TestExtractBuildArchiveRejectsInvalidInput checks unsafe entries and corruption.
func TestExtractBuildArchiveRejectsInvalidInput(t *testing.T) {
	file := archiveFixtureEntry{tar.Header{Name: "file", Mode: 0o644}, "content"}
	raw := tarFixture(t, file)
	badHeader := bytes.Clone(raw)
	badHeader[0] ^= 1
	badTrailer := gzipFixture(t, raw)
	badTrailer[len(badTrailer)-8] ^= 1

	for _, tt := range []struct {
		name, diagnostic string
		payload          []byte
	}{
		{"escape", "unsafe tar path", gzipFixture(t, tarFixture(t, archiveFixtureEntry{tar.Header{Name: "../escaped"}, "bad"}))},
		{"absolute", "unsafe tar path", gzipFixture(t, tarFixture(t, archiveFixtureEntry{tar.Header{Name: "/escaped"}, "bad"}))},
		{"alias", "duplicate tar path", gzipFixture(t, tarFixture(t, file, archiveFixtureEntry{tar.Header{Name: "./file"}, "bad"}))},
		{"symlink", "unsupported tar entry type", gzipFixture(t, tarFixture(t, archiveFixtureEntry{header: tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "file"}}))},
		{"hard link", "unsupported tar entry type", gzipFixture(t, tarFixture(t, archiveFixtureEntry{header: tar.Header{Name: "link", Typeflag: tar.TypeLink, Linkname: "file"}}))},
		{"fifo", "unsupported tar entry type", gzipFixture(t, tarFixture(t, archiveFixtureEntry{header: tar.Header{Name: "fifo", Typeflag: tar.TypeFifo}}))},
		{"not gzip", "open gzip stream", raw},
		{"corrupt header", "read tar header", gzipFixture(t, badHeader)},
		{"truncated file", "unexpected EOF", gzipFixture(t, raw[:512+2])},
		{"missing tar end markers", "missing its end markers", gzipFixture(t, raw[:1024])},
		{"one tar end marker", "missing its end markers", gzipFixture(t, raw[:1536])},
		{"trailing data", "unexpected data after end of tar archive", gzipFixture(t, append(bytes.Clone(raw), 1))},
		{"corrupt gzip trailer", "invalid checksum", badTrailer},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			archive := writeConfig(t, root, "archive", string(tt.payload))
			_, err := extractBuildArchive(context.Background(), archive, filepath.Join(root, "unpacked"))
			if err == nil || !strings.Contains(err.Error(), tt.diagnostic) {
				t.Fatalf("want %q, got %v", tt.diagnostic, err)
			}
			if _, err := os.Lstat(filepath.Join(root, "escaped")); !os.IsNotExist(err) {
				t.Fatalf("extraction wrote outside its destination: %v", err)
			}
		})
	}
}

// TestExtractBuildArchiveAcceptsGitPAXMetadata checks ordinary Git archive metadata and valid empty tar files.
func TestExtractBuildArchiveAcceptsGitPAXMetadata(t *testing.T) {
	raw := tarFixture(t,
		archiveFixtureEntry{header: tar.Header{
			Name: "pax_global_header", Typeflag: tar.TypeXGlobalHeader,
			PAXRecords: map[string]string{"commentary": "This is a test archive."},
		}},
		archiveFixtureEntry{tar.Header{Name: "source"}, "contents"},
	)
	if err := unpackBuildTar(bytes.NewReader(raw), t.TempDir(), buildArchiveMaxBytes, buildArchiveMaxEntries); err != nil {
		t.Fatalf("Git-style global PAX metadata rejected: %v", err)
	}
	if err := unpackBuildTar(bytes.NewReader(tarFixture(t)), t.TempDir(), buildArchiveMaxBytes, buildArchiveMaxEntries); err != nil {
		t.Fatalf("valid empty tar rejected: %v", err)
	}
	if err := unpackBuildTar(bytes.NewReader(nil), t.TempDir(), buildArchiveMaxBytes, buildArchiveMaxEntries); err == nil ||
		!strings.Contains(err.Error(), "missing its end markers") {
		t.Fatalf("empty stream accepted as tar: %v", err)
	}
	unsafe := tarFixture(t,
		archiveFixtureEntry{header: tar.Header{
			Name: "pax_global_header", Typeflag: tar.TypeXGlobalHeader,
			PAXRecords: map[string]string{"path": "../escaped"},
		}},
		archiveFixtureEntry{tar.Header{Name: "safe"}, "contents"},
	)
	if err := unpackBuildTar(bytes.NewReader(unsafe), t.TempDir(), buildArchiveMaxBytes, buildArchiveMaxEntries); err == nil ||
		!strings.Contains(err.Error(), "unsupported global PAX record") {
		t.Fatalf("global path override accepted: %v", err)
	}
}

// TestUnpackBuildTarLimits checks exact boundaries for expanded data and entry count.
func TestUnpackBuildTarLimits(t *testing.T) {
	raw := tarFixture(t,
		archiveFixtureEntry{tar.Header{Name: "one"}, "1"},
		archiveFixtureEntry{tar.Header{Name: "two"}, "2"},
	)
	for _, tt := range []struct {
		name, diagnostic string
		bytes, entries   int
	}{
		{"at both limits", "", len(raw), 2},
		{"over byte limit", "expanded bytes", len(raw) - 1, 2},
		{"over byte limit in padding", "expanded bytes", len(raw) + 1, 2},
		{"over entry limit", "exceeds 1 entries", len(raw), 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			payload := raw
			if tt.name == "over byte limit in padding" {
				payload = append(bytes.Clone(raw), 0, 0)
			}
			err := unpackBuildTar(bytes.NewReader(payload), t.TempDir(), int64(tt.bytes), tt.entries)
			if tt.diagnostic == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.diagnostic) {
				t.Fatalf("want %q, got %v", tt.diagnostic, err)
			}
		})
	}
}
