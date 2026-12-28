package benchregistry

import (
	"fmt"
	"regexp"
)

type Kind string

const (
	Spec     Kind = "spec"
	Task     Kind = "task"
	Pipeline Kind = "pipeline"
	Contract Kind = "contract"
)

type Entry struct {
	Kind   Kind
	ID     string
	Format string
	Path   string
}

var (
	semanticID    = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)
	versionSuffix = regexp.MustCompile(`-v[0-9]+$`)
)

var entries = []Entry{
	{Spec, "exact-match", "yaml", "tools/bench/specs/exact-match.yaml"},
	{Spec, "prompt-cache-token-hit-rate", "yaml", "tools/bench/specs/prompt-cache-token-hit-rate.yaml"},
	{Spec, "recovery-aware-comparison", "yaml", "tools/bench/specs/recovery-aware-comparison.yaml"},
	{Task, "crossfile-nav", "toml", "tools/bench/tasks/crossfile-nav.toml"},
	{Task, "ephemeral-midfact", "toml", "tools/bench/tasks/ephemeral-midfact.toml"},
	{Task, "fact-midfile", "toml", "tools/bench/tasks/fact-midfile.toml"},
	{Task, "structured-diff", "toml", "tools/bench/tasks/structured-diff.toml"},
	{Task, "log-tail-error", "toml", "tools/bench/tasks/log-tail-error.toml"},
	{Task, "grep-noise", "toml", "tools/bench/tasks/grep-noise.toml"},
	{Task, "failure-passthrough", "toml", "tools/bench/tasks/failure-passthrough.toml"},
	{Task, "read-config-first", "toml", "tools/bench/tasks/read-config-first.toml"},
	{Task, "read-config-repeated", "toml", "tools/bench/tasks/read-config-repeated.toml"},
	{Task, "read-paged-first", "toml", "tools/bench/tasks/read-paged-first.toml"},
	{Task, "read-paged-repeated", "toml", "tools/bench/tasks/read-paged-repeated.toml"},
	{Task, "read-window-first", "toml", "tools/bench/tasks/read-window-first.toml"},
	{Task, "read-window-repeated", "toml", "tools/bench/tasks/read-window-repeated.toml"},
	{Pipeline, "aggressive-keep-ends", "toml", "tools/bench/pipelines/aggressive-keep-ends.toml"},
	{Pipeline, "aggressive-head", "toml", "tools/bench/pipelines/aggressive-head.toml"},
	{Pipeline, "conservative-a-recover", "toml", "tools/bench/pipelines/conservative-a-recover.toml"},
	{Pipeline, "conservative-a", "toml", "tools/bench/pipelines/conservative-a.toml"},
	{Pipeline, "keep-ends-mid", "toml", "tools/bench/pipelines/keep-ends-mid.toml"},
	{Pipeline, "sanitize", "toml", "tools/bench/pipelines/sanitize.toml"},
	{Pipeline, "passthrough", "toml", "tools/bench/pipelines/passthrough.toml"},
	{Contract, "cache-reuse", "json", "tools/bench/contracts/cache-reuse.json"},
}

type Registry struct {
	byKey   map[string]Entry
	entries []Entry
}

func Active() Registry {
	registry, err := New(entries)
	if err != nil {
		panic(err)
	}
	return registry
}

func New(source []Entry) (Registry, error) {
	r := Registry{byKey: make(map[string]Entry), entries: append([]Entry(nil), source...)}
	for _, entry := range source {
		if !semanticID.MatchString(entry.ID) || versionSuffix.MatchString(entry.ID) {
			return Registry{}, fmt.Errorf("invalid %s ID %q: use a versionless semantic ID", entry.Kind, entry.ID)
		}
		key := string(entry.Kind) + "\x00" + entry.ID
		if _, exists := r.byKey[key]; exists {
			return Registry{}, fmt.Errorf("duplicate %s ID %q", entry.Kind, entry.ID)
		}
		r.byKey[key] = entry
	}
	return r, nil
}

func (r Registry) Lookup(kind Kind, id string) (Entry, error) {
	if !semanticID.MatchString(id) || versionSuffix.MatchString(id) {
		return Entry{}, &InvalidIDError{Kind: kind, ID: id}
	}
	entry, ok := r.byKey[string(kind)+"\x00"+id]
	if !ok {
		return Entry{}, &UnknownIDError{Kind: kind, ID: id}
	}
	return entry, nil
}

// InvalidIDError reports a selector that is not a registered ID's shape.
type InvalidIDError struct {
	Kind Kind
	ID   string
}

func (e *InvalidIDError) Error() string {
	return fmt.Sprintf("invalid %s ID %q: paths and versions are not accepted", e.Kind, e.ID)
}

// UnknownIDError reports a well-formed selector that nothing is registered for.
type UnknownIDError struct {
	Kind Kind
	ID   string
}

func (e *UnknownIDError) Error() string { return fmt.Sprintf("unknown %s ID %q", e.Kind, e.ID) }

func (r Registry) Entries(kind Kind) []Entry {
	result := make([]Entry, 0)
	for _, entry := range r.entries {
		if entry.Kind == kind {
			result = append(result, entry)
		}
	}
	return result
}
