// Package benchdata embeds the published benchmark methodologies and the
// OpenCode plugin files of the benchmark image in the ktx binary while keeping
// their source files available to external tooling.
package benchdata

import (
	"embed"
	"errors"
	"io/fs"

	"github.com/jgabor/ktx/plugins/opencode"
)

//go:embed specs/*.yaml
var methodologies embed.FS

//go:embed optimize/*
var optimization embed.FS

//go:embed opencode-plugin/package.json opencode-plugin/collector.ts
var benchmarkPlugin embed.FS

// OpenCodePlugin returns the package files the benchmark image installs, by
// name. They are evidence to compare and retain; ktx never installs them.
func OpenCodePlugin() (map[string][]byte, error) {
	files := map[string][]byte{"server.ts": opencode.ServerPlugin}
	for _, name := range []string{"collector.ts", "package.json"} {
		data, err := benchmarkPlugin.ReadFile("opencode-plugin/" + name)
		if err != nil {
			return nil, err
		}
		files[name] = data
	}
	return files, nil
}

// OptimizationAssets returns the bounded controlled qualification inputs.
// These are deliberately independent from the mechanical screening generators.
func OptimizationAssets() (map[string][]byte, error) {
	assets := map[string][]byte{}
	for _, name := range []string{"qualification.toml", "qualification.txt"} {
		data, err := optimization.ReadFile("optimize/" + name)
		if err != nil {
			return nil, err
		}
		assets[name] = data
	}
	return assets, nil
}

// ReadMethodology returns a registered benchmark spec and its repository-relative path.
func ReadMethodology(id string) ([]byte, string, error) {
	if id == "" {
		id = "exact-match"
	}
	name := map[string]string{
		"exact-match":                 "specs/exact-match.yaml",
		"prompt-cache-token-hit-rate": "specs/prompt-cache-token-hit-rate.yaml",
		"recovery-aware-comparison":   "specs/recovery-aware-comparison.yaml",
	}[id]
	if name == "" {
		return nil, "", fs.ErrNotExist
	}
	data, err := methodologies.ReadFile(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "tools/bench/" + name, fs.ErrNotExist
		}
		return nil, "tools/bench/" + name, err
	}
	return data, "tools/bench/" + name, nil
}
