package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type packageSource struct {
	pkg packageID
	source
}

func selectSources(selection packageSelection) []packageSource {
	seen := make(map[string]bool)
	var sources []packageSource
	for _, id := range selection.order {
		src := selection.catalog[id.Name].source
		if !seen[src.SHA256] {
			seen[src.SHA256] = true
			sources = append(sources, packageSource{pkg: id, source: src})
		}
	}
	return sources
}

func cacheEntryPath(cacheDir, digest string) (string, error) {
	normalized, err := normalizeSHA256(digest)
	if err != nil {
		return "", err
	}
	return filepath.Join(cacheDir, "sha256", normalized), nil
}

func verifyCacheEntry(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect cache entry %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("cache entry %q is not a regular file; inspect or remove it", path)
	}

	file, err := os.Open(path)
	if err != nil {
		return false, fmt.Errorf("open cache entry %q: %w", path, err)
	}
	hash := sha256.New()
	_, err = io.Copy(hash, file)
	if err := errors.Join(err, file.Close()); err != nil {
		return false, fmt.Errorf("read cache entry %q: %w", path, err)
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != filepath.Base(path) {
		return false, fmt.Errorf("cache entry %q failed SHA-256 verification; inspect or remove it", path)
	}
	return true, nil
}
