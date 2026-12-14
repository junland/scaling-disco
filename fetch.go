package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type packageSource struct {
	pkg packageID
	source
}

// selectSources keeps the first source for each digest in dependency order.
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

// writeFetch resolves the selected packages before accessing the cache and reports paths only after all sources are verified.
func writeFetch(ctx context.Context, out io.Writer, machinePath, recipesDir, cacheDir string, requested []string) error {
	selection, err := loadSelection(machinePath, recipesDir, requested)
	if err != nil {
		return err
	}

	client := newFetchClient()
	defer client.CloseIdleConnections()
	var listing strings.Builder
	for _, entry := range selectSources(selection) {
		path, err := cacheSource(ctx, client, cacheDir, entry.source)
		if err != nil {
			return fmt.Errorf("fetch %s: %w", entry.pkg, err)
		}
		fmt.Fprintf(&listing, "sha256=%s path=%q\n", entry.SHA256, path)
	}
	if _, err := io.WriteString(out, listing.String()); err != nil {
		return fmt.Errorf("write fetch results: %w", err)
	}
	return nil
}

// cacheEntryPath derives a cache path from a validated digest rather than a source URL.
func cacheEntryPath(cacheDir, digest string) (string, error) {
	normalized, err := normalizeSHA256(digest)
	if err != nil {
		return "", err
	}
	return filepath.Join(cacheDir, "sha256", normalized), nil
}

// verifyCacheEntry compares a regular file's SHA-256 digest against its filename.
// A missing file reports a cache miss; an invalid entry returns an error.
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

// newFetchClient sets a finite request deadline and preserves the encoded response bytes for hashing.
func newFetchClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Minute,
		Transport: &http.Transport{
			Proxy:              http.ProxyFromEnvironment,
			DisableCompression: true,
		},
	}
}

// cacheSource returns the path of a verified source and downloads it only on a cache miss.
func cacheSource(ctx context.Context, client *http.Client, cacheDir string, src source) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, err := cacheEntryPath(cacheDir, src.SHA256)
	if err != nil {
		return "", err
	}
	hit, err := verifyCacheEntry(path)
	if err != nil {
		return "", err
	}
	if !hit {
		if err := downloadSource(ctx, client, src.URL, path); err != nil {
			return "", err
		}
	}
	return path, nil
}

// downloadSource stages and verifies a response before publishing it without replacing an existing entry.
func downloadSource(ctx context.Context, client *http.Client, rawURL, path string) (err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return errors.New("invalid HTTP source URL")
	}
	resp, err := client.Do(req)
	if err != nil {
		return sourceHTTPError("request source", err)
	}
	body := resp.Body
	closeBody := func() error {
		if body == nil {
			return nil
		}
		err := body.Close()
		body = nil
		if err != nil {
			return sourceHTTPError("close source response", err)
		}
		return nil
	}
	defer func() {
		if closeErr := closeBody(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("request source: HTTP status %d (expected 200)", resp.StatusCode)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create source cache: %w", err)
	}
	temp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return fmt.Errorf("create temporary cache file: %w", err)
	}
	defer func() {
		if removeErr := os.Remove(temp.Name()); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("clean up temporary cache file: %w", removeErr))
		}
	}()

	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(temp, hash), body)
	if copyErr != nil {
		var diskErr *os.PathError
		if errors.As(copyErr, &diskErr) && diskErr.Path == temp.Name() {
			copyErr = fmt.Errorf("write temporary cache file: %w", diskErr)
		} else {
			copyErr = sourceHTTPError("read source response", copyErr)
		}
	}
	if err := errors.Join(copyErr, temp.Close(), closeBody()); err != nil {
		return err
	}
	if got, want := fmt.Sprintf("%x", hash.Sum(nil)), filepath.Base(path); got != want {
		return fmt.Errorf("source SHA-256 mismatch: expected %s, got %s", want, got)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Link(temp.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			// A concurrent fetch may have published this digest first.
			hit, verifyErr := verifyCacheEntry(path)
			if verifyErr != nil {
				return verifyErr
			}
			if hit {
				return nil
			}
		}
		return fmt.Errorf("publish cache entry: %w", err)
	}
	return nil
}

// sourceHTTPError classifies transfer failures without exposing URLs from the original error.
func sourceHTTPError(action string, err error) error {
	// HTTP errors can include the original or redirected URL, including secrets.
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%s: %w", action, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err):
		return fmt.Errorf("%s: %w", action, context.DeadlineExceeded)
	case errors.Is(err, io.ErrUnexpectedEOF):
		return fmt.Errorf("%s: incomplete response", action)
	default:
		return fmt.Errorf("%s: HTTP transfer failed; check the source URL and connectivity", action)
	}
}
