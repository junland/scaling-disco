package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// buildNative creates a fresh run and removes it if the build fails.
func buildNative(ctx context.Context, out, errOut io.Writer, selection packageSelection, cc, cacheDir, outDir string) (err error) {
	root, err := filepath.Abs(outDir)
	if err != nil {
		return fmt.Errorf("resolve build output: %w", err)
	}
	if needsStagedHostTools(selection) && strings.ContainsRune(root, os.PathListSeparator) {
		return fmt.Errorf("build output path %q contains the PATH separator %q, which is unsupported with host tool dependencies", root, os.PathListSeparator)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return fmt.Errorf("create build output: %w", err)
	}
	runDir, err := os.MkdirTemp(root, "build-*")
	if err != nil {
		return fmt.Errorf("create private build run: %w", err)
	}
	defer func() {
		if err != nil {
			if cleanupErr := removeBuildRun(runDir); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("clean up build run: %w", cleanupErr))
			}
		}
	}()

	archivesDir := filepath.Join(runDir, "archives")
	if err := prepareBuildArchives(ctx, selection, cacheDir, archivesDir); err != nil {
		return err
	}
	trees, err := prepareBuildTrees(ctx, selection, archivesDir, runDir)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(archivesDir); err != nil {
		return fmt.Errorf("remove private source archives: %w", err)
	}
	var listing strings.Builder
	for _, id := range selection.order {
		if err := executeBuildPackage(ctx, errOut, selection, id, trees[id], cc, runDir); err != nil {
			return err
		}
		fmt.Fprintf(&listing, "%s path=%q\n", id, buildRoleDir(runDir, "stage", id))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := io.WriteString(out, listing.String()); err != nil {
		return fmt.Errorf("write build results: %w", err)
	}
	return nil
}

// needsStagedHostTools reports whether any selected recipe depends on a host package.
func needsStagedHostTools(selection packageSelection) bool {
	for _, id := range selection.order {
		for _, dep := range selection.catalog[id.Name].dependencies {
			if dep.Role == host {
				return true
			}
		}
	}
	return false
}

// removeBuildRun restores private directory permissions before removing a failed run.
func removeBuildRun(runDir string) error {
	info, err := os.Lstat(runDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var chmodErr error
	if info.IsDir() {
		chmodErr = os.Chmod(runDir, 0o700)
		if chmodErr == nil {
			chmodErr = filepath.WalkDir(runDir, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() {
					return os.Chmod(path, 0o700)
				}
				return nil
			})
		}
	}
	return errors.Join(chmodErr, os.RemoveAll(runDir))
}

// buildRoleDir returns a run-local directory for one package and role.
func buildRoleDir(runDir, name string, id packageID) string {
	return filepath.Join(runDir, name, string(id.Role), id.Name)
}

// executeBuildPackage runs the planned recipe steps with package-local staging and scratch directories.
func executeBuildPackage(ctx context.Context, logs io.Writer, selection packageSelection, id packageID, workDir, cc, runDir string) error {
	r := selection.catalog[id.Name]
	steps, err := expandTasks(id, r, selection.machine.Target)
	if err != nil {
		return err
	}
	dest := buildRoleDir(runDir, "stage", id)
	scratch := buildRoleDir(runDir, "scratch", id)
	home, tmp := filepath.Join(scratch, "home"), filepath.Join(scratch, "tmp")
	for _, dir := range []string{dest, home, tmp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("prepare directories for %s: %w", id, err)
		}
	}
	path := buildPath(selection, id, runDir)
	for _, step := range steps {
		if step.ID.Step == "fetch" || step.ID.Step == "unpack" {
			continue
		}
		argv := step.Args
		if step.Script != "" {
			argv = []string{"/bin/sh", "-c", step.Script}
		} else if step.ID.Step == "install" {
			argv = append(argv, "DESTDIR="+dest)
		}
		env := []string{"DESTDIR=" + dest, "HOME=" + home, "TMPDIR=" + tmp, "CC=" + cc, "PATH=" + path}
		for key, value := range step.Env {
			switch key {
			case "DESTDIR", "HOME", "TMPDIR", "CC", "PATH":
				continue
			}
			if key == "" || strings.ContainsAny(key, "=\x00") {
				return fmt.Errorf("%s: invalid environment name %q", step.ID, key)
			}
			env = append(env, key+"="+value)
		}
		if err := runBuildStep(ctx, logs, workDir, path, argv, env); err != nil {
			return fmt.Errorf("%s: %w", step.ID, err)
		}
	}
	return nil
}

// buildPath puts direct host tools first, then transitive host tools and the caller's PATH.
func buildPath(selection packageSelection, id packageID, runDir string) string {
	seen := make(map[packageID]bool)
	queue := orderedPackages(selection.catalog[id.Name].dependencies)
	var paths []string
	for len(queue) > 0 {
		dep := queue[0]
		queue = queue[1:]
		if seen[dep] {
			continue
		}
		seen[dep] = true
		if dep.Role == host {
			stage := buildRoleDir(runDir, "stage", dep)
			paths = append(paths, filepath.Join(stage, "bin"), filepath.Join(stage, "usr", "bin"))
		}
		queue = append(queue, orderedPackages(selection.catalog[dep.Name].dependencies)...)
	}
	return strings.Join(append(paths, os.Getenv("PATH")), string(os.PathListSeparator))
}

// findBuildCommand resolves bare command names using the same PATH as the recipe.
func findBuildCommand(name, workDir, path string) (string, error) {
	if strings.ContainsRune(name, filepath.Separator) {
		return name, nil
	}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(workDir, dir)
		}
		if exe, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return exe, nil
		}
	}
	return "", fmt.Errorf("find %q on build PATH: %w", name, exec.ErrNotFound)
}

// runBuildStep executes one step and stops its process group on cancellation or failure.
func runBuildStep(ctx context.Context, logs io.Writer, workDir, path string, argv, env []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	exe, err := findBuildCommand(argv[0], workDir, path)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, exe, argv[1:]...)
	cmd.Args[0] = argv[0]
	cmd.Dir, cmd.Env = workDir, env
	cmd.Stdout, cmd.Stderr = logs, logs
	setBuildProcessGroup(cmd)
	if err := cmd.Run(); err != nil {
		if cmd.ProcessState != nil {
			err = errors.Join(err, stopBuildGroup(cmd.Process.Pid))
		}
		return errors.Join(err, ctx.Err())
	}
	return nil
}

// probeNativeCompiler runs cc -dumpmachine and terminates its process group on cancellation.
func probeNativeCompiler(ctx context.Context, cc, path string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, cc, "-dumpmachine")
	cmd.Env = []string{"PATH=" + path, "LC_ALL=C"}
	cmd.Stderr = io.Discard
	setBuildProcessGroup(cmd)
	return cmd.Output()
}

// setBuildProcessGroup bounds pipe waits and kills descendants when a command is canceled.
func setBuildProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return stopBuildGroup(cmd.Process.Pid) }
	cmd.WaitDelay = time.Second
}

// stopBuildGroup kills the recipe process group if any members are still present.
func stopBuildGroup(pid int) error {
	err := syscall.Kill(-pid, syscall.SIGKILL)
	if err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("terminate recipe process group: %w", err)
	}
	return nil
}

// prepareBuildArchives copies and verifies each unique source before any extraction.
func prepareBuildArchives(ctx context.Context, selection packageSelection, cacheDir, archivesDir string) error {
	if err := os.Mkdir(archivesDir, 0o700); err != nil {
		return fmt.Errorf("create private archive directory: %w", err)
	}
	for _, entry := range selectSources(selection) {
		if err := ctx.Err(); err != nil {
			return err
		}
		path, err := cacheEntryPath(cacheDir, entry.SHA256)
		if err != nil {
			return fmt.Errorf("prepare source for %s: %w", entry.pkg, err)
		}
		if err := copyBuildArchive(ctx, path, filepath.Join(archivesDir, entry.SHA256)); err != nil {
			return fmt.Errorf("prepare source for %s: %w", entry.pkg, err)
		}
	}
	return nil
}

// copyBuildArchive copies one regular cache entry and verifies the bytes written.
func copyBuildArchive(ctx context.Context, path, dest string) (err error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("cache entry %q is missing; run fetch first: %w", path, err)
	}
	if err != nil {
		return fmt.Errorf("inspect cache entry %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("cache entry %q is not a regular file; inspect or remove it", path)
	}
	// Refuse a link replacement and do not block if the entry was replaced by a FIFO.
	src, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return fmt.Errorf("open cache entry %q: %w", path, err)
	}
	defer func() {
		if closeErr := src.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close cache entry %q: %w", path, closeErr))
		}
	}()
	opened, err := src.Stat()
	if err != nil {
		return fmt.Errorf("inspect opened cache entry %q: %w", path, err)
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return fmt.Errorf("cache entry %q changed while opening; retry the build", path)
	}

	dst, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create private archive: %w", err)
	}
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(dst, hash), buildReader{ctx, src})
	if err := errors.Join(copyErr, dst.Close()); err != nil {
		return fmt.Errorf("copy cache entry %q: %w", path, err)
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != filepath.Base(path) {
		return fmt.Errorf("cache entry %q failed SHA-256 verification; inspect or remove it", path)
	}
	return nil
}

type buildReader struct {
	ctx context.Context
	io.Reader
}

// Read checks for cancellation before reading more build input.
func (r buildReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
