package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// writeBuild validates inputs and runs the native package build.
func writeBuild(ctx context.Context, out, errOut io.Writer, machinePath, recipesDir, cacheDir, outDir string, requested []string) error {
	selection, err := loadSelection(machinePath, recipesDir, requested)
	if err != nil {
		return err
	}
	cc, err := nativeCompiler(ctx, selection.machine.Target)
	if err != nil {
		return err
	}
	return buildNative(ctx, out, errOut, selection, cc, cacheDir, outDir)
}

// nativeCompiler locates cc and checks that it targets the selected native Linux platform.
func nativeCompiler(ctx context.Context, target string) (string, error) {
	if runtime.GOOS != "linux" {
		return "", errors.New("build requires a native Linux host")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		return "", fmt.Errorf("find native compiler cc on PATH: %w", err)
	}
	if !filepath.IsAbs(cc) {
		return "", fmt.Errorf("native compiler must have an absolute path, got %q", cc)
	}
	cmd := exec.CommandContext(ctx, cc, "-dumpmachine")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C"}
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("query native compiler with cc -dumpmachine: %w", err)
	}
	triple := strings.TrimSpace(string(output))
	if err := checkNativeTarget(runtime.GOARCH, triple, target); err != nil {
		return "", err
	}
	return cc, nil
}

// checkNativeTarget checks the compiler architecture and requires an exact target triple match.
func checkNativeTarget(goarch, triple, target string) error {
	arch, _, _ := strings.Cut(triple, "-")
	switch arch {
	case "x86_64":
		arch = "amd64"
	case "i386", "i486", "i586", "i686":
		arch = "386"
	case "aarch64":
		arch = "arm64"
	case "armv5tel", "armv6l", "armv7l":
		arch = "arm"
	case "mipsel":
		arch = "mipsle"
	case "mips64el":
		arch = "mips64le"
	case "powerpc64":
		arch = "ppc64"
	case "powerpc64le":
		arch = "ppc64le"
	case "loongarch64":
		arch = "loong64"
	}
	if !targetTriple.MatchString(triple) || !strings.Contains("-"+triple+"-", "-linux-") || arch != goarch {
		return fmt.Errorf("compiler target %q is not native to linux/%s", triple, goarch)
	}
	if target != triple {
		return fmt.Errorf("target %q does not match native compiler target %q (cc -dumpmachine); cross builds are not supported", target, triple)
	}
	return nil
}
