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

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errOut io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(out, "Usage: scaling-disco {plan|fetch} [options] PACKAGE [PACKAGE ...]")
		return 0
	}
	if len(args) == 0 || (args[0] != "plan" && args[0] != "fetch") {
		fmt.Fprintln(errOut, "Expected the plan or fetch command. See scaling-disco --help.")
		return 2
	}

	fetch := args[0] == "fetch"
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(errOut)
	machine := flags.String("machine", "", "HCL machine file (required)")
	recipes := flags.String("recipes", "", "directory of HCL package recipes (required)")
	var cacheDir, cacheUsage string
	if fetch {
		flags.StringVar(&cacheDir, "cache", "", "directory for verified source files (required)")
		cacheUsage = " --cache DIR"
	}
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "Usage: scaling-disco %s --machine FILE --recipes DIR%s PACKAGE [PACKAGE ...]\n", flags.Name(), cacheUsage)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *machine == "" || *recipes == "" || (fetch && cacheDir == "") || flags.NArg() == 0 {
		flags.Usage()
		return 2
	}

	var err error
	if fetch {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		err = writeFetch(ctx, out, *machine, *recipes, cacheDir, flags.Args())
	} else {
		err = writePlan(out, *machine, *recipes, flags.Args())
	}
	if err != nil {
		var diags hcl.Diagnostics
		if errors.As(err, &diags) {
			for _, diag := range diags {
				fmt.Fprintln(errOut, diag.Error())
			}
		} else {
			fmt.Fprintln(errOut, err)
		}
		return 1
	}
	return 0
}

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
