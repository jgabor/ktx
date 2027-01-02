//go:build mage

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const benchResultsPage = "docs/benchmarks.md"

// BenchResults regenerates the offline tables of docs/benchmarks.md.
func BenchResults() error {
	return hermeticTarget("benchResults", func() error { return benchResults(true) })
}

// BenchResultsCheck fails when those tables differ from a fresh run.
func BenchResultsCheck() error {
	return hermeticTarget("benchResultsCheck", benchResultsCheck)
}

func benchResultsCheck() error {
	return benchResults(false)
}

func benchResults(write bool) error {
	if err := Build(); err != nil {
		return err
	}
	binary, err := filepath.Abs(binaryPath())
	if err != nil {
		return err
	}
	corpus, err := corpusTables(binary)
	if err != nil {
		return err
	}
	screen, err := screenTable(binary)
	if err != nil {
		return err
	}
	tables := map[string]string{"corpus": corpus.files, "pipelines": corpus.pipelines, "screen": screen}

	raw, err := os.ReadFile(benchResultsPage)
	if err != nil {
		return err
	}
	page := string(raw)
	var stale []string
	for _, name := range []string{"corpus", "pipelines", "screen"} {
		committed, updated, err := replaceBenchBlock(page, name, tables[name])
		if err != nil {
			return err
		}
		if tableCells(committed) != tableCells(tables[name]) {
			stale = append(stale, name)
			page = updated
		}
	}
	switch {
	case len(stale) == 0:
		return nil
	case write:
		return os.WriteFile(benchResultsPage, []byte(page), 0o644)
	default:
		return fmt.Errorf("%s tables are stale (%s); run `mage benchResults`", benchResultsPage, strings.Join(stale, ", "))
	}
}

// replaceBenchBlock returns the text between the markers of one table and the
// page with that text replaced.
func replaceBenchBlock(page, name, table string) (string, string, error) {
	begin, end := "<!-- bench:"+name+":begin -->\n", "<!-- bench:"+name+":end -->"
	before, rest, found := strings.Cut(page, begin)
	if !found {
		return "", "", fmt.Errorf("%s lacks %q", benchResultsPage, strings.TrimSpace(begin))
	}
	committed, after, found := strings.Cut(rest, end)
	if !found {
		return "", "", fmt.Errorf("%s lacks %q", benchResultsPage, end)
	}
	return committed, before + begin + "\n" + table + "\n" + end + after, nil
}

var tablePadding = regexp.MustCompile(`[ \t]+|-{2,}`)

// tableCells drops column padding, so reformatting a table does not make it stale.
func tableCells(table string) string {
	return strings.TrimSpace(tablePadding.ReplaceAllStringFunc(table, func(run string) string {
		if run[0] == '-' {
			return "-"
		}
		return ""
	}))
}

// isolatedKtx runs one ktx command with its own empty home and database, and
// the given configuration as the user configuration.
func isolatedKtx(binary, configPath string) (func(stdin []byte, args ...string) ([]byte, error), func(), error) {
	root, err := os.MkdirTemp("", "ktx-bench-results-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(root) }
	values := map[string]string{}
	for _, name := range applicationRootVariables {
		values[name] = filepath.Join(root, strings.ToLower(name))
		if err := os.MkdirAll(values[name], 0o700); err != nil {
			cleanup()
			return nil, nil, err
		}
	}
	if configPath != "" {
		data, err := os.ReadFile(configPath)
		if err == nil {
			err = os.MkdirAll(filepath.Join(values["XDG_CONFIG_HOME"], "ktx"), 0o700)
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(values["XDG_CONFIG_HOME"], "ktx", "ktx.toml"), data, 0o600)
		}
		if err != nil {
			cleanup()
			return nil, nil, err
		}
	}
	environment := verificationEnvironment(os.Environ(), values)
	return func(stdin []byte, args ...string) ([]byte, error) {
		command := exec.Command(binary, args...)
		command.Env = environment
		command.Stdin = bytes.NewReader(stdin)
		var stderr bytes.Buffer
		command.Stderr = &stderr
		output, err := command.Output()
		if err != nil {
			return nil, fmt.Errorf("ktx %s: %w: %s", strings.Join(args, " "), err, stderr.String())
		}
		return output, nil
	}, cleanup, nil
}

type corpusResult struct{ files, pipelines string }

func corpusTables(binary string) (corpusResult, error) {
	var manifest struct {
		Facts []string `json:"all_facts"`
	}
	data, err := os.ReadFile("tools/bench/corpus/MANIFEST.json")
	if err == nil {
		err = json.Unmarshal(data, &manifest)
	}
	if err != nil {
		return corpusResult{}, fmt.Errorf("read corpus manifest: %w", err)
	}
	inputs, err := filepath.Glob("tools/bench/corpus/*.txt")
	if err != nil {
		return corpusResult{}, err
	}
	pipelines, err := filepath.Glob("tools/bench/pipelines/*.toml")
	if err != nil {
		return corpusResult{}, err
	}

	files := "| File | Raw bytes | Delivered bytes | Saved | Facts visible |\n| --- | ---: | ---: | ---: | ---: |\n"
	totals := "| Pipeline | Raw bytes | Delivered bytes | Saved | Facts visible |\n| --- | ---: | ---: | ---: | ---: |\n"
	// The example config comes first: it fills the per-file table.
	for index, configPath := range append([]string{"ktx.example.toml"}, pipelines...) {
		ktx, cleanup, err := isolatedKtx(binary, configPath)
		if err != nil {
			return corpusResult{}, err
		}
		defer cleanup()
		var total benchSizes
		for _, path := range inputs {
			raw, err := os.ReadFile(path)
			if err != nil {
				return corpusResult{}, err
			}
			input, err := json.Marshal(map[string]string{"command": "cat " + filepath.ToSlash(path)})
			if err != nil {
				return corpusResult{}, err
			}
			event, err := json.Marshal(map[string]any{"tool": "bash", "input": string(input), "output": string(raw), "is_error": false})
			if err != nil {
				return corpusResult{}, err
			}
			response, err := ktx(event, "hook")
			if err != nil {
				return corpusResult{}, err
			}
			var delivered struct {
				Output *string `json:"output"`
			}
			if err := json.Unmarshal(response, &delivered); err != nil || delivered.Output == nil {
				return corpusResult{}, fmt.Errorf("ktx hook returned no output for %s: %v", path, err)
			}
			sizes := benchSizes{raw: len(raw), delivered: len(*delivered.Output)}
			for _, fact := range manifest.Facts {
				if bytes.Contains(raw, []byte(fact)) {
					sizes.facts++
					if strings.Contains(*delivered.Output, fact) {
						sizes.visible++
					}
				}
			}
			if index == 0 {
				files += sizes.row("`" + filepath.Base(path) + "`")
			}
			total = benchSizes{total.raw + sizes.raw, total.delivered + sizes.delivered, total.facts + sizes.facts, total.visible + sizes.visible}
		}
		if index == 0 {
			files += total.row("Total")
			continue
		}
		totals += total.row("`" + strings.TrimSuffix(filepath.Base(configPath), ".toml") + "`")
	}
	return corpusResult{files: files, pipelines: totals}, nil
}

type benchSizes struct{ raw, delivered, facts, visible int }

func (s benchSizes) row(label string) string {
	return fmt.Sprintf("| %s | %s | %s | %s | %d of %d |\n", label,
		thousands(s.raw), thousands(s.delivered), percentSaved(s.raw, s.delivered), s.visible, s.facts)
}

func screenTable(binary string) (string, error) {
	const anchor = "tools/bench/screen-configs/keep-ends-100-50.toml"
	configs, err := filepath.Glob("tools/bench/screen-configs/*.toml")
	if err != nil {
		return "", err
	}
	configs = append([]string{"tools/bench/pipelines/passthrough.toml"}, configs...)
	args := []string{"bench", "screen", "--population", "tools/bench/evidence/configuration-screen-population-v1.json", "--anchor-config", anchor, "--format", "json"}
	for _, path := range configs {
		args = append(args, "--config", path)
	}
	ktx, cleanup, err := isolatedKtx(binary, "")
	if err != nil {
		return "", err
	}
	defer cleanup()
	output, err := ktx(nil, args...)
	if err != nil {
		return "", err
	}
	var report struct {
		Configurations []struct {
			ID        string `json:"config_id"`
			Raw       int    `json:"raw_bytes"`
			Delivered int    `json:"delivered_bytes"`
			FactsPass bool   `json:"controlled_facts_pass"`
		} `json:"configurations"`
		Advanced []string `json:"advanced_config_ids"`
	}
	if err := json.Unmarshal(output, &report); err != nil {
		return "", fmt.Errorf("read screen report: %w", err)
	}
	if len(report.Configurations) != len(configs) {
		return "", fmt.Errorf("screen returned %d configurations, want %d", len(report.Configurations), len(configs))
	}
	table := "| Configuration | Raw bytes | Delivered bytes | Saved | Facts pass | Advances |\n| --- | ---: | ---: | ---: | --- | --- |\n"
	// The report lists configurations in the order they were passed.
	for index, result := range report.Configurations {
		table += fmt.Sprintf("| `%s` | %s | %s | %s | %s | %s |\n", strings.TrimSuffix(filepath.Base(configs[index]), ".toml"),
			thousands(result.Raw), thousands(result.Delivered), percentSaved(result.Raw, result.Delivered),
			yesNo(result.FactsPass), yesNo(slices.Contains(report.Advanced, result.ID)))
	}
	return table, nil
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func percentSaved(raw, delivered int) string {
	if raw == 0 {
		return "0.0%"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(raw-delivered)/float64(raw))
}

func thousands(value int) string {
	digits := strconv.Itoa(value)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}
