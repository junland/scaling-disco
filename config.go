package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/gohcl"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"
)

type machine struct {
	Target   string
	Features map[string]bool
}

type role string

const (
	host   role = "host"
	target role = "target"
)

type packageID struct {
	Role role
	Name string
}

// String returns the package identifier in role:name form.
func (p packageID) String() string { return string(p.Role) + ":" + p.Name }

type source struct {
	URL    string
	SHA256 string
}

type recipe struct {
	version      string
	source       source
	dependencies []packageID
	template     buildTemplate
	env          map[string]string
	tools        map[string]string
}

type buildTemplate struct {
	name          string
	configureArgs []string
	build         string
	install       string
}

type recipeBlock struct {
	Name     string            `hcl:"name,label"`
	Range    hcl.Range         `hcl:",def_range"`
	Version  string            `hcl:"version"`
	Env      map[string]string `hcl:"env,optional"`
	Tools    map[string]string `hcl:"tools,optional"`
	Source   sourceBlock       `hcl:"source,block"`
	Deps     []dependencyBlock `hcl:"dependency,block"`
	Template templateBlock     `hcl:"template,block"`
}

type sourceBlock struct {
	URL    string    `hcl:"url"`
	SHA256 string    `hcl:"sha256"`
	Range  hcl.Range `hcl:",def_range"`
}

type dependencyBlock struct {
	Role  string    `hcl:"role,label"`
	Name  string    `hcl:"name,label"`
	Range hcl.Range `hcl:",def_range"`
}

type templateBlock struct {
	Name   string    `hcl:"name,label"`
	Params hcl.Body  `hcl:",remain"`
	Range  hcl.Range `hcl:",def_range"`
}

var (
	packageName  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+-]*$`)
	targetTriple = regexp.MustCompile(`^[a-zA-Z0-9_]+(-[a-zA-Z0-9_.]+){2,}$`)
)

// readHCL parses a regular file and preserves HCL source locations in diagnostics.
func readHCL(path string) (*hcl.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: expected a regular HCL file", path)
	}
	file, diags := hclparse.NewParser().ParseHCLFile(path)
	if diags.HasErrors() {
		return nil, diags
	}
	return file, nil
}

// loadMachine reads a machine definition and validates its target triple.
func loadMachine(path string) (machine, error) {
	var config struct {
		Target      string          `hcl:"target"`
		Features    map[string]bool `hcl:"features,optional"`
		TargetRange hcl.Range       `hcl:"target,attr_value_range"`
	}
	file, err := readHCL(path)
	if err != nil {
		return machine{}, err
	}
	if diags := gohcl.DecodeBody(file.Body, nil, &config); diags.HasErrors() {
		return machine{}, diags
	}
	if !targetTriple.MatchString(config.Target) {
		return machine{}, fmt.Errorf("%s: invalid target triple %q", config.TargetRange, config.Target)
	}
	return machine{Target: config.Target, Features: config.Features}, nil
}

// loadCatalog evaluates HCL recipes in one directory against the machine and rejects duplicate package names.
func loadCatalog(dir string, m machine) (map[string]recipe, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	features := make(map[string]cty.Value, len(m.Features))
	for name, enabled := range m.Features {
		features[name] = cty.BoolVal(enabled)
	}
	ctx := &hcl.EvalContext{Variables: map[string]cty.Value{
		"machine": cty.ObjectVal(map[string]cty.Value{
			"target":   cty.StringVal(m.Target),
			"features": cty.ObjectVal(features),
		}),
	}}

	catalog := make(map[string]recipe)
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".hcl" {
			continue
		}
		file, err := readHCL(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		var config struct {
			Packages []recipeBlock `hcl:"package,block"`
		}
		if diags := gohcl.DecodeBody(file.Body, ctx, &config); diags.HasErrors() {
			return nil, diags
		}
		for _, block := range config.Packages {
			if _, duplicate := catalog[block.Name]; duplicate {
				return nil, fmt.Errorf("%s: duplicate recipe for %q", block.Range, block.Name)
			}
			r, err := decodeRecipe(block, ctx)
			if err != nil {
				return nil, err
			}
			catalog[block.Name] = r
		}
	}
	if len(catalog) == 0 {
		return nil, fmt.Errorf("%s: recipe catalog contains no package blocks", dir)
	}
	return catalog, nil
}

// decodeRecipe validates the package metadata, source, and dependency roles before building a recipe.
func decodeRecipe(block recipeBlock, ctx *hcl.EvalContext) (recipe, error) {
	if !packageName.MatchString(block.Name) {
		return recipe{}, fmt.Errorf("%s: invalid package name %q", block.Range, block.Name)
	}
	if strings.TrimSpace(block.Version) == "" {
		return recipe{}, fmt.Errorf("%s: package %q requires a non-empty version", block.Range, block.Name)
	}
	u, err := url.Parse(block.Source.URL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return recipe{}, fmt.Errorf("%s: package %q source URL must be an absolute HTTP(S) URL", block.Source.Range, block.Name)
	}
	digest, err := normalizeSHA256(block.Source.SHA256)
	if err != nil {
		return recipe{}, fmt.Errorf("%s: package %q source %w", block.Source.Range, block.Name, err)
	}

	deps := make([]packageID, 0, len(block.Deps))
	for _, dep := range block.Deps {
		r := role(dep.Role)
		if r != host && r != target {
			return recipe{}, fmt.Errorf("%s: package %q dependency %q has invalid role %q (expected host or target)", dep.Range, block.Name, dep.Name, r)
		}
		if !packageName.MatchString(dep.Name) {
			return recipe{}, fmt.Errorf("%s: package %q has invalid dependency name %q", dep.Range, block.Name, dep.Name)
		}
		deps = append(deps, packageID{Role: r, Name: dep.Name})
	}
	preset, err := decodeTemplate(block.Name, block.Template, ctx)
	if err != nil {
		return recipe{}, err
	}
	return recipe{
		version: block.Version, source: source{block.Source.URL, digest},
		dependencies: deps, template: preset, env: block.Env, tools: block.Tools,
	}, nil
}

// normalizeSHA256 accepts a 64-digit hexadecimal SHA-256 digest and returns it in lowercase.
func normalizeSHA256(digest string) (string, error) {
	sum, err := hex.DecodeString(digest)
	if err != nil || len(sum) != sha256.Size {
		return "", fmt.Errorf("SHA-256 must be 64 hex digits")
	}
	return hex.EncodeToString(sum), nil
}

// decodeTemplate evaluates the parameters for a supported build template without executing its commands.
func decodeTemplate(pkg string, block templateBlock, ctx *hcl.EvalContext) (buildTemplate, error) {
	switch block.Name {
	case "autotools":
		var params struct {
			ConfigureArgs []string `hcl:"configure_args,optional"`
		}
		if diags := gohcl.DecodeBody(block.Params, ctx, &params); diags.HasErrors() {
			return buildTemplate{}, diags
		}
		return buildTemplate{name: block.Name, configureArgs: params.ConfigureArgs}, nil
	case "script":
		var params struct {
			Build   string `hcl:"build"`
			Install string `hcl:"install"`
		}
		if diags := gohcl.DecodeBody(block.Params, ctx, &params); diags.HasErrors() {
			return buildTemplate{}, diags
		}
		if strings.TrimSpace(params.Build) == "" || strings.TrimSpace(params.Install) == "" {
			return buildTemplate{}, fmt.Errorf("%s: package %q script template requires non-empty build and install commands", block.Range, pkg)
		}
		return buildTemplate{name: block.Name, build: params.Build, install: params.Install}, nil
	default:
		return buildTemplate{}, fmt.Errorf("%s: package %q uses unknown template %q", block.Range, pkg, block.Name)
	}
}
