package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/hashicorp/hcl/v2"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errOut io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(out, "Usage: scaling-disco plan [options] PACKAGE [PACKAGE ...]")
		return 0
	}
	if len(args) == 0 || args[0] != "plan" {
		fmt.Fprintln(errOut, "Expected the plan command. See scaling-disco --help.")
		return 2
	}

	flags := flag.NewFlagSet("plan", flag.ContinueOnError)
	flags.SetOutput(errOut)
	machine := flags.String("machine", "", "HCL machine file (required)")
	recipes := flags.String("recipes", "", "directory of HCL package recipes (required)")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: scaling-disco plan --machine FILE --recipes DIR PACKAGE [PACKAGE ...]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *machine == "" || *recipes == "" || flags.NArg() == 0 {
		flags.Usage()
		return 2
	}

	if err := writePlan(out, *machine, *recipes, flags.Args()); err != nil {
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
	m, err := loadMachine(machinePath)
	if err != nil {
		return err
	}
	catalog, err := loadCatalog(recipesDir, m)
	if err != nil {
		return err
	}
	order, err := resolvePackages(catalog, requested)
	if err != nil {
		return err
	}

	var listing strings.Builder
	keys := make(map[taskID]string)
	buildHost := runtime.GOOS + "/" + runtime.GOARCH
	for _, id := range order {
		tasks, err := expandTasks(id, catalog[id.Name], m.Target)
		if err != nil {
			return err
		}
		for _, t := range tasks {
			key, err := taskKey(t, m.Target, buildHost, keys)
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
