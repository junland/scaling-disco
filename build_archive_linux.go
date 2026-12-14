package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	buildArchiveMaxBytes   = 1 << 30
	buildArchiveMaxEntries = 100_000
)

// prepareBuildTrees extracts a separate tree for every selected role and package.
func prepareBuildTrees(ctx context.Context, selection packageSelection, archivesDir, runDir string) (map[packageID]string, error) {
	trees := make(map[packageID]string, len(selection.order))
	for _, id := range selection.order {
		dest := buildRoleDir(runDir, "src", id)
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return nil, fmt.Errorf("create source tree parent for %s: %w", id, err)
		}
		digest := selection.catalog[id.Name].source.SHA256
		workDir, err := extractBuildArchive(ctx, filepath.Join(archivesDir, digest), dest)
		if err != nil {
			return nil, fmt.Errorf("unpack %s (sha256=%s): %w", id, digest, err)
		}
		trees[id] = workDir
	}
	return trees, nil
}

// extractBuildArchive opens a verified private archive and returns the recipe working directory.
func extractBuildArchive(ctx context.Context, archive, dest string) (workDir string, err error) {
	file, err := os.Open(archive)
	if err != nil {
		return "", fmt.Errorf("open private archive: %w", err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close private archive: %w", closeErr))
		}
	}()

	gz, err := gzip.NewReader(buildReader{ctx, file})
	if err != nil {
		return "", fmt.Errorf("open gzip stream: %w", err)
	}
	if err := os.Mkdir(dest, 0o700); err != nil {
		return "", fmt.Errorf("create private source tree: %w", errors.Join(err, gz.Close()))
	}
	unpackErr := unpackBuildTar(buildReader{ctx, gz}, dest, buildArchiveMaxBytes, buildArchiveMaxEntries)
	if err := errors.Join(unpackErr, gz.Close()); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		return "", fmt.Errorf("inspect source tree: %w", err)
	}
	if len(entries) == 1 && entries[0].IsDir() {
		return filepath.Join(dest, entries[0].Name()), nil
	}
	return dest, nil
}

// unpackBuildTar confines archive entries to a fresh tree and limits expanded bytes and entries.
func unpackBuildTar(input io.Reader, dest string, maxBytes int64, maxEntries int) error {
	stream := &io.LimitedReader{R: input, N: maxBytes + 1}
	counted := &countingReader{Reader: stream}
	tr := tar.NewReader(counted)
	seen := make(map[string]bool)
	entries := 0
	for {
		headerStart := counted.n
		header, err := tr.Next()
		if stream.N == 0 {
			return fmt.Errorf("archive exceeds %d expanded bytes", maxBytes)
		}
		if err == io.EOF {
			// Reading to gzip EOF also checks the stream checksum and size.
			headerBytes := counted.n - headerStart
			paddingStart := counted.n
			err := checkTarPadding(stream)
			if stream.N == 0 {
				return fmt.Errorf("archive exceeds %d expanded bytes", maxBytes)
			}
			if err != nil {
				return err
			}
			if headerBytes+counted.n-paddingStart < 1024 {
				return errors.New("tar archive is missing its end markers")
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("read tar header: %w", err)
		}
		if entries == maxEntries {
			return fmt.Errorf("archive exceeds %d entries", maxEntries)
		}
		entries++
		if header.Typeflag == tar.TypeXGlobalHeader {
			if err := validateGlobalPAXRecords(header); err != nil {
				return err
			}
			continue
		}
		name := path.Clean(header.Name)
		if path.IsAbs(header.Name) || name == ".." || strings.HasPrefix(name, "../") || header.Name == "" {
			return fmt.Errorf("unsafe tar path %q", header.Name)
		}
		if seen[name] {
			return fmt.Errorf("duplicate tar path %q", header.Name)
		}
		seen[name] = true
		if header.Size >= stream.N {
			return fmt.Errorf("archive exceeds %d expanded bytes", maxBytes)
		}
		if err := extractTarEntry(tr, filepath.Join(dest, name), header); err != nil {
			return fmt.Errorf("extract tar entry %q: %w", header.Name, err)
		}
	}
}

type countingReader struct {
	io.Reader
	n int64
}

// Read counts bytes consumed from the tar stream.
func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.n += int64(n)
	return n, err
}

// validateGlobalPAXRecords rejects metadata that could redirect or reshape extracted entries.
func validateGlobalPAXRecords(header *tar.Header) error {
	for key := range header.PAXRecords {
		if key == "path" || key == "linkpath" || key == "size" || strings.HasPrefix(key, "GNU.sparse.") {
			return fmt.Errorf("unsupported global PAX record %q", key)
		}
	}
	return nil
}

// checkTarPadding reads to gzip EOF and permits only zero padding after the tar end marker.
func checkTarPadding(r io.Reader) error {
	var buf [32 * 1024]byte
	for {
		n, err := r.Read(buf[:])
		if bytes.Count(buf[:n], []byte{0}) != n {
			return errors.New("unexpected data after end of tar archive")
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read gzip trailer: %w", err)
		}
	}
}

// extractTarEntry creates a regular file or directory without replacing any file.
func extractTarEntry(tr *tar.Reader, dest string, header *tar.Header) error {
	switch header.Typeflag {
	case tar.TypeDir:
		return os.MkdirAll(dest, 0o700)
	case tar.TypeReg:
		for key := range header.PAXRecords {
			if strings.HasPrefix(key, "GNU.sparse.") {
				return errors.New("sparse tar files are not supported")
			}
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return err
		}
		file, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(file, tr)
		if copyErr == nil {
			copyErr = file.Chmod(0o600 | os.FileMode(header.Mode)&0o111)
		}
		return errors.Join(copyErr, file.Close())
	default:
		return fmt.Errorf("unsupported tar entry type %q; only regular files and directories are supported", header.Typeflag)
	}
}
