package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jgabor/ktx/internal/config"
	"github.com/jgabor/ktx/internal/pipeline"
	"github.com/jgabor/ktx/internal/pipeline/stages"
)

// The example lists every built-in stage, and each setting it shows disabled
// must work when a user turns it on.
func TestExampleConfigShowsWorkingFeatures(t *testing.T) {
	example := readDocumentationFile(t, filepath.Join(repositoryRoot(t), "ktx.example.toml"))
	for _, name := range stages.BuiltinStageNames() {
		if !regexp.MustCompile(`(?m)^#   ` + regexp.QuoteMeta(name) + `[ :]`).MatchString(example) {
			t.Errorf("ktx.example.toml does not list the %s stage", name)
		}
	}

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(dir, "ktx"), 0o700); err != nil {
		t.Fatal(err)
	}
	enabled := regexp.MustCompile(`(?m)^#([^ \n])`).ReplaceAllString(example, "$1")
	if enabled == example {
		t.Fatal("ktx.example.toml shows no disabled settings")
	}
	if err := os.WriteFile(filepath.Join(dir, "ktx", "ktx.toml"), []byte(enabled), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.LoadLogs(); err != nil {
		t.Fatal(err)
	}
	registry := pipeline.NewRegistry()
	stages.RegisterBuiltins(registry)
	for name, profile := range cfg.Profiles {
		for _, token := range profile.Stages {
			if _, ok, err := registry.Lookup(token); !ok || err != nil {
				t.Errorf("profile %s: stage %q: found %v, error %v", name, token, ok, err)
			}
		}
	}
}

func TestPipelineContractDocumentationMatchesBehavior(t *testing.T) {
	root := repositoryRoot(t)
	assertContractText(t,
		readDocumentationFile(t, filepath.Join(root, ".agents", "skills", "ktx", "references", "pipelines.md")),
		[]string{"preserving outer blank lines", "byte length/4", "can be cut mid-line"},
		[]string{"remove outer blank lines", "characters/4, snap to a newline"},
	)
	assertContractText(t,
		readDocumentationFile(t, filepath.Join(root, "internal", "pipeline", "stages", "token_budget.go")),
		[]string{"estimates tokens from byte length", "can cut mid-line otherwise"},
		[]string{"four-characters-per-token", "no line is cut mid-way"},
	)
}

func TestVerificationDocumentationMatchesMageVerify(t *testing.T) {
	root := repositoryRoot(t)
	for _, relative := range []string{
		filepath.Join("docs", "development.md"),
		filepath.Join(".agents", "skills", "ktx", "references", "benchmarks-development.md"),
	} {
		contents := readDocumentationFile(t, filepath.Join(root, relative))
		assertContractText(t, contents,
			[]string{"test", "vet", "lint", "build", "govulncheck", "portable replay", "golangci-lint"},
			[]string{"and then the\nportable replay gate", "requires `golangci-lint` and enforces"},
		)
	}
}

func TestStatsHelpUsesFirstArtifactAuthority(t *testing.T) {
	for name, printHelp := range map[string]func(*bytes.Buffer){
		"summary":   func(w *bytes.Buffer) { printStatsSummaryHelp(w) },
		"breakdown": func(w *bytes.Buffer) { printStatsBreakdownHelp(w) },
		"refetch":   func(w *bytes.Buffer) { printStatsRefetchHelp(w) },
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			printHelp(&out)
			assertContractText(t, out.String(),
				[]string{"earliest retained compressed artifact", "lexicographically smallest artifact ID"},
				[]string{"latest retained compressed artifact", "lexicographically greatest artifact ID"},
			)
		})
	}
}

func TestToolOutcomeContractSurfacesMatchBehavior(t *testing.T) {
	root := repositoryRoot(t)
	var hookHelp bytes.Buffer
	printHookHelp(&hookHelp)
	for name, contents := range map[string]string{
		"help":        hookHelp.String(),
		"runbook":     readDocumentationFile(t, filepath.Join(root, "docs", "guides", "pipelines.md")),
		"agent-guide": readDocumentationFile(t, filepath.Join(root, ".agents", "skills", "ktx", "references", "pipelines.md")),
	} {
		t.Run(name, func(t *testing.T) {
			assertContractText(t, contents,
				[]string{"is_error=false", "is_error=true", "explicit success", "explicit failure", "unknown", "exit_code", "Codex 0.144.4", "Claude Code 2.1.304", "PostToolUse", "updatedToolOutput", "tool_response", "caller assertion"},
				[]string{"success route can also match an unknown", "missing is_error matches success"},
			)
		})
	}
}

func TestLoggingContractSurfacesMatchBehavior(t *testing.T) {
	root := repositoryRoot(t)
	var help bytes.Buffer
	printHelp(&help)
	helpText := help.String()
	helpText = helpText[strings.Index(helpText, "Logging:"):strings.Index(helpText, "Run 'ktx")]
	for name, contents := range map[string]string{
		"help":    helpText,
		"runbook": readDocumentationFile(t, filepath.Join(root, "docs", "guides", "logging.md")),
	} {
		t.Run(name, func(t *testing.T) {
			assertContractText(t, contents, []string{
				"[logs]", "error", "debug", "info", "warn", "off",
				"absolute", "best-effort", "sensitive", "stderr",
			}, []string{"rotation", "16 KiB", "5 MiB", "25 ms", "50 ms", "adapter", "runtime_surface", "config show"})
		})
	}
	assertContractText(t, helpText, []string{"XDG state", "nine typed fields", "no retry", "Unsafe targets"}, nil)

	runbook := readDocumentationFile(t, filepath.Join(root, "docs", "guides", "logging.md"))
	for _, field := range []string{
		"`timestamp`", "`level`", "`event`", "`ktx_command`", "`executable_path`", "`database_path`", "`failure_class`", "`operation_phase`",
		"`elapsed_wait_nanoseconds`",
	} {
		if !strings.Contains(runbook, field) {
			t.Errorf("logging runbook is missing field %s", field)
		}
	}
	assertContractText(t, runbook,
		[]string{"payloads", "database content", "SQL", "raw driver errors", "credentials", "secrets", "arbitrary fields"}, nil)
}

func TestOutcomeReportContractsPublishCurrentSchemasAndDenominators(t *testing.T) {
	root := repositoryRoot(t)
	var summaryHelp, breakdownHelp, dbHelp bytes.Buffer
	printStatsSummaryHelp(&summaryHelp)
	printStatsBreakdownHelp(&breakdownHelp)
	printDBHelp(&dbHelp)

	assertContractText(t, summaryHelp.String(),
		[]string{"schema_version 11", "prompt_cache_token_hit_rate_pct", "trusted-ingress authority", "empty population has null coverage", "percentage units", "measured zero", "all accepted models and providers", "weighting them by tokens", "request hit rate", "no separate schema version"},
		[]string{"cache_read_share", "runtime_reported_cost_usd", "api_equivalent_estimated_cost_usd", "sum(cache_read)"})
	assertContractText(t, breakdownHelp.String(),
		[]string{"schema_version 5", "Known is success+error", "total is known+unknown", "no separate schema version", "do not report per-group outcome rates"}, nil)
	assertContractText(t, dbHelp.String(),
		[]string{"report schema 3", "population is all tool calls", "error rate is error/known", "coverage is known/total", "round to 2 decimals"}, nil)

	for _, relative := range []string{
		filepath.Join("docs", "reference", "stats.md"),
		filepath.Join(".agents", "skills", "ktx", "references", "database-telemetry.md"),
	} {
		contents := readDocumentationFile(t, filepath.Join(root, relative))
		assertContractText(t, contents,
			[]string{"Summary schema 11", "breakdown schema 5", "report schema 3", "prompt_cache_token_hit_rate_pct", "trusted ingress", "historical", "coverage_pct", "percentage units", "measured zero", "all accepted", "providers and models", "token-weighted", "known_calls = successful_calls + error_calls", "outcome_coverage_pct = known_calls / total_calls * 100", "no separate schema version"},
			[]string{"version 1 breakdown command"},
		)
	}
	for _, relative := range []string{
		filepath.Join(".agents", "skills", "ktx", "SKILL.md"),
		filepath.Join(".agents", "skills", "ktx", "references", "cli.md"),
	} {
		assertContractText(t, readDocumentationFile(t, filepath.Join(root, relative)),
			[]string{"prompt_cache_token_hit_rate_pct", "percentage", "provider request hit"},
			[]string{"cache_read_share", "runtime_reported_cost_usd", "api_equivalent_estimated_cost_usd"},
		)
	}
}

func TestBenchmarkNamespaceCommentListsPublicFamilies(t *testing.T) {
	contents := readDocumentationFile(t, filepath.Join(repositoryRoot(t), "internal", "cli", "bench.go"))
	assertContractText(t, contents,
		[]string{"run, report, export, compare, rank", "validate, agent, and corpus"},
		[]string{"surface ships two subcommands"},
	)
}

func TestBenchPreflightContractSurfacesMatchBehavior(t *testing.T) {
	root := repositoryRoot(t)
	var help bytes.Buffer
	printBenchHelp(&help)
	for name, contents := range map[string]string{
		"help":        help.String(),
		"development": readDocumentationFile(t, filepath.Join(root, "docs", "development.md")),
		"runbook":     readDocumentationFile(t, filepath.Join(root, "docs", "guides", "benchmarking.md")),
		"agent-guide": readDocumentationFile(t, filepath.Join(root, ".agents", "skills", "ktx", "references", "benchmarks-development.md")),
	} {
		t.Run(name, func(t *testing.T) {
			assertContractText(t, contents,
				[]string{"returns before task loading"},
				[]string{"loads the task before preflight"},
			)
		})
	}
}

func TestCurrentCacheAwareBenchmarkEntryPointsMatchHelp(t *testing.T) {
	root := repositoryRoot(t)
	var help bytes.Buffer
	printBenchHelp(&help)
	for name, contents := range map[string]string{
		"help":            help.String(),
		"development":     readDocumentationFile(t, filepath.Join(root, "docs", "development.md")),
		"runbook":         readDocumentationFile(t, filepath.Join(root, "docs", "guides", "benchmarking.md")),
		"agent-guide":     readDocumentationFile(t, filepath.Join(root, "AGENTS.md")),
		"skill-reference": readDocumentationFile(t, filepath.Join(root, ".agents", "skills", "ktx", "references", "benchmarks-development.md")),
	} {
		t.Run(name, func(t *testing.T) {
			assertContractText(t, contents,
				[]string{"--spec prompt-cache-token-hit-rate"},
				[]string{"--methodology "})
		})
	}
	for name, contents := range map[string]string{
		"help":            help.String(),
		"development":     readDocumentationFile(t, filepath.Join(root, "docs", "development.md")),
		"runbook":         readDocumentationFile(t, filepath.Join(root, "docs", "guides", "benchmarking.md")),
		"agent-guide":     readDocumentationFile(t, filepath.Join(root, "AGENTS.md")),
		"skill-reference": readDocumentationFile(t, filepath.Join(root, ".agents", "skills", "ktx", "references", "benchmarks-development.md")),
	} {
		t.Run(name+"-contract", func(t *testing.T) {
			assertContractText(t, contents,
				[]string{"summary schema 5", "cache-reuse-v2", "provider-internal"}, nil)
		})
	}
	assertContractText(t, help.String(),
		[]string{"--warmup N (default 1), --rounds N (default 5)"}, nil)

	contract := readDocumentationFile(t, filepath.Join(root, "docs", "reference", "cache-reuse-metric-contract.md"))
	assertContractText(t, contract,
		[]string{"current machine-readable authority", "contracts/cache-reuse.json", "summary schema 5", "provider-internal claims"},
		[]string{"Future collection, derivation, and\nrendering work must implement that versioned contract"})
}

func TestCurrentPromptCacheTerminologyAppearsInChangelog(t *testing.T) {
	assertContractText(t, readDocumentationFile(t, filepath.Join(repositoryRoot(t), "CHANGELOG.md")),
		[]string{"methodology v6", "summary schema 5", "cache-reuse-v2"}, nil)
}

func assertContractText(t *testing.T, contents string, required, forbidden []string) {
	t.Helper()
	for _, issue := range contractTextIssues(contents, required, forbidden) {
		t.Error(issue)
	}
}

func contractTextIssues(contents string, required, forbidden []string) []string {
	var issues []string
	for _, text := range required {
		if !strings.Contains(contents, text) {
			issues = append(issues, "contract is missing "+strconv.Quote(text))
		}
	}
	for _, text := range forbidden {
		if strings.Contains(contents, text) {
			issues = append(issues, "contract retains stale wording "+strconv.Quote(text))
		}
	}
	return issues
}
