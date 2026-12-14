// Package main plans embedded Linux builds, fetches sources, and stages native packages.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/hashicorp/hcl/v2"
)

// main runs the CLI with process arguments and propagates its exit status.
func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run dispatches a CLI subcommand. It returns 0 for success or help,
// 2 for invalid usage, and 1 for command or output errors.
func run(args []string, out, errOut io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		if _, err := fmt.Fprintln(out, "Usage: scaling-disco {plan|fetch|build} [options] PACKAGE [PACKAGE ...]"); err != nil {
			return reportError(errOut, fmt.Errorf("write help: %w", err))
		}
		return 0
	}
	if len(args) == 0 || (args[0] != "plan" && args[0] != "fetch" && args[0] != "build") {
		if _, err := fmt.Fprintln(errOut, "Expected the plan, fetch, or build command. See scaling-disco --help."); err != nil {
			return 1
		}
		return 2
	}

	build := args[0] == "build"
	usesCache := args[0] != "plan"
	var usage strings.Builder
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(&usage)
	machine := flags.String("machine", "", "HCL machine file (required)")
	recipes := flags.String("recipes", "", "directory of HCL package recipes (required)")
	var cacheDir, outDir, extraUsage string
	var allowUnsandboxed bool
	if usesCache {
		flags.StringVar(&cacheDir, "cache", "", "directory for verified source files (required)")
		extraUsage = " --cache DIR"
	}
	if build {
		flags.StringVar(&outDir, "out", "", "directory for build runs and staged output (required)")
		flags.BoolVar(&allowUnsandboxed, "allow-unsandboxed", false, "allow trusted recipe commands to run with host access (required)")
		extraUsage += " --out DIR --allow-unsandboxed"
	}
	flags.Usage = func() {
		fmt.Fprintf(&usage, "Usage: scaling-disco %s --machine FILE --recipes DIR%s PACKAGE [PACKAGE ...]\n", flags.Name(), extraUsage)
		flags.PrintDefaults()
	}
	parseErr := flags.Parse(args[1:])
	if parseErr != nil || *machine == "" || *recipes == "" || (usesCache && cacheDir == "") || (build && outDir == "") || flags.NArg() == 0 {
		if parseErr == nil {
			flags.Usage()
		}
		if _, err := io.WriteString(errOut, usage.String()); err != nil {
			return 1
		}
		if errors.Is(parseErr, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if build && !allowUnsandboxed {
		return reportError(errOut, errors.New("build requires --allow-unsandboxed: trusted recipe commands run with host filesystem and network access"))
	}

	var err error
	if usesCache {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if build {
			err = writeBuild(ctx, out, errOut, *machine, *recipes, cacheDir, outDir, flags.Args())
		} else {
			err = writeFetch(ctx, out, *machine, *recipes, cacheDir, flags.Args())
		}
	} else {
		err = writePlan(out, *machine, *recipes, flags.Args())
	}
	if err != nil {
		return reportError(errOut, err)
	}
	return 0
}

// reportError writes individual HCL diagnostics when available and returns a failure exit code.
func reportError(errOut io.Writer, err error) int {
	var diags hcl.Diagnostics
	if errors.As(err, &diags) {
		for _, diag := range diags {
			if _, err := fmt.Fprintln(errOut, diag.Error()); err != nil {
				break
			}
		}
	} else {
		// If stderr is unavailable, the exit status still signals failure.
		_, _ = fmt.Fprintln(errOut, err)
	}
	return 1
}

// writePlan lists tasks in dependency order with stable keys. It does not
// fetch sources or run recipe commands.
func writePlan(out io.Writer, machinePath, recipesDir string, requested []string) error {
	selection, err := loadSelection(machinePath, recipesDir, requested)
	if err != nil {
		return err
	}

	var listing strings.Builder
	keys := make(map[taskID]string)
	buildHost := runtime.GOOS + "/" + runtime.GOARCH
	for _, id := range selection.order {
		tasks, err := expandTasks(id, selection.catalog[id.Name], selection.machine.Target)
		if err != nil {
			return err
		}
		for _, t := range tasks {
			key, err := taskKey(t, selection.machine.Target, buildHost, keys)
			if err != nil {
				return err
			}
			keys[t.ID] = key
			deps := make([]string, 0, len(t.Deps))
			for _, dep := range t.Deps {
				deps = append(deps, dep.String())
			}
			listedDeps := strings.Join(deps, ",")
			if listedDeps == "" {
				listedDeps = "-"
			}
			fmt.Fprintf(&listing, "%s key=%s deps=%s\n", t.ID, key, listedDeps)
		}
	}
	if _, err := io.WriteString(out, listing.String()); err != nil {
		return fmt.Errorf("write build plan: %w", err)
	}
	return nil
}
