// `ktx config` — inspect active pipeline configuration.
//
// Reads-only verb that returns the parsed ktx.toml's pipeline
// configuration. Pair with `ktx plugin list` (which shows the
// registry: what stages CAN run) vs `ktx config show` (which shows
// what stages WILL run per profile). SOLID separation: plugin owns
// CRUD, config owns inspect.
//
// Subcommands:
//
//	ktx config show [--format json|text]
//
// JSON output includes profiles and routes.
//
// DatabaseNone: config inspection operates on ktx.toml only.
package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"

	"github.com/jgabor/ktx/internal/config"
)

// configCommandFunc is the dispatch entry point.
func configCommandFunc(ctx *DispatchContext) (any, error) {
	args := ctx.Args
	if len(args) == 0 {
		return nil, usageError("ktx config: missing subcommand; run 'ktx config --help'")
	}
	sub := args[0]
	switch sub {
	case "show":
		format := ctx.Format
		for _, arg := range args[1:] {
			if arg != "--json" {
				return nil, usageError("ktx config show: unexpected argument %q", arg)
			}
			format = FormatJSON
		}
		return configShow(format, ctx.Stdout)
	default:
		return nil, usageError("ktx config: unknown subcommand %q; run 'ktx config --help'", sub)
	}
}

// configShow reads ktx.toml and prints the active pipeline
// configuration. JSON preserves the profiles and routes fields.
func configShow(format string, stdout io.Writer) (any, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, usageError("ktx config show: %v", err)
	}
	if cfg == nil {
		cfg = &config.Config{}
	}
	profiles := cfg.Profiles
	if profiles == nil {
		profiles = map[string]config.Profile{}
	}
	// Always include "default" even when the ktx.toml has no
	// [pipeline.default] table — the passthrough path.
	if _, ok := profiles["default"]; !ok {
		profiles["default"] = config.Profile{}
	}

	if format == FormatText {
		return configShowText(stdout, cfg, profiles)
	}

	// JSON (default)
	return configShowJSON(stdout, cfg, profiles, cfg.Routes)
}

// configShowJSON renders the profiles and routes as a JSON envelope.
// Empty stages arrays are emitted as [] (not null) so agents can
// unmarshal without nil-checking. Empty routes is emitted as [].
//
// timeout and recover_footer are the values in effect: a profile without its
// own setting shows the one it inherits.
func configShowJSON(stdout io.Writer, cfg *config.Config, profiles map[string]config.Profile, routes []config.RouteRule) (any, error) {
	type profileEntry struct {
		Stages        []string `json:"stages"`
		Timeout       string   `json:"timeout"`
		RecoverFooter bool     `json:"recover_footer"`
	}
	out := make(map[string]profileEntry, len(profiles))
	for name, p := range profiles {
		stages := p.Stages
		if stages == nil {
			stages = []string{}
		}
		out[name] = profileEntry{
			Stages:        stages,
			Timeout:       config.ResolveTimeout(cfg, name).String(),
			RecoverFooter: config.ResolveRecoverFooter(cfg, name),
		}
	}
	type routeEntry struct {
		Tool          string `json:"tool"`
		CommandPrefix string `json:"command_prefix"`
		CommandRegex  string `json:"command_regex"`
		Subcommand    string `json:"subcommand"`
		ExitStatus    string `json:"exit_status"`
		Profile       string `json:"profile"`
	}
	routeOut := make([]routeEntry, 0, len(routes))
	for _, r := range routes {
		commandRegex := routeCommandRegex(r)
		routeOut = append(routeOut, routeEntry{
			Tool:          r.Tool,
			CommandPrefix: r.CommandPrefix,
			CommandRegex:  commandRegex,
			Subcommand:    r.Subcommand,
			ExitStatus:    r.ExitStatus,
			Profile:       r.Profile,
		})
	}
	envelope := map[string]any{
		"profiles": out,
		"routes":   routeOut,
	}
	_ = json.NewEncoder(stdout).Encode(envelope)
	return nil, nil
}

// routeCommandRegex returns the configured pattern, or "" for a wildcard.
func routeCommandRegex(route config.RouteRule) string {
	if route.CommandRegex == nil {
		return ""
	}
	return route.CommandRegex.String()
}

// routePredicates renders every match field of a route on one line. An empty
// field is a wildcard.
func routePredicates(route config.RouteRule) string {
	return fmt.Sprintf("tool=%q command_prefix=%q command_regex=%q subcommand=%q exit_status=%q",
		route.Tool, route.CommandPrefix, routeCommandRegex(route), route.Subcommand, route.ExitStatus)
}

// configShowText renders a human-readable table: one row per profile
// with the settings in effect and the comma-separated stages list, then one row
// per route in match order with its target profile and match fields.
func configShowText(stdout io.Writer, cfg *config.Config, profiles map[string]config.Profile) (any, error) {
	fmt.Fprintln(stdout, "PROFILE    TIMEOUT    RECOVER_FOOTER  STAGES")
	// Sorted with "default" first, then alphabetical.
	names := make([]string, 0, len(profiles))
	for n := range profiles {
		if n != "default" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	names = append([]string{"default"}, names...)
	for _, name := range names {
		stages := profiles[name].Stages
		stagesStr := "(none)"
		if len(stages) > 0 {
			stagesStr = ""
			for i, s := range stages {
				if i > 0 {
					stagesStr += ", "
				}
				stagesStr += s
			}
		}
		fmt.Fprintf(stdout, "%-10s %-10s %-15t %s\n", name, config.ResolveTimeout(cfg, name), config.ResolveRecoverFooter(cfg, name), stagesStr)
	}
	if len(cfg.Routes) > 0 {
		fmt.Fprintln(stdout, "\nROUTE TO   MATCH (first match wins)")
		for _, r := range cfg.Routes {
			fmt.Fprintf(stdout, "%-10s %s\n", r.Profile, routePredicates(r))
		}
	}
	return nil, nil
}

// init registers the `ktx config` verb.
func init() {
	Register("config", RegisterOptions{
		Subcommands:   []string{"show"},
		Description:   "inspect active pipeline configuration",
		FormatDefault: FormatJSON,
		Help:          printConfigHelp,
	}, configCommandFunc)
}

// printConfigHelp writes the `ktx config` help.
func printConfigHelp(w io.Writer) {
	fmt.Fprintln(w, "ktx config — inspect active pipeline configuration")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage: ktx config show [--format json|text]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Shows every profile's stages, timeout and recovery footer setting, and the")
	fmt.Fprintln(w, "routes. A profile without its own timeout or footer setting shows the one in")
	fmt.Fprintln(w, "effect.")
	fmt.Fprintln(w, "The 'default' profile is always present (the passthrough path when no")
	fmt.Fprintln(w, "ktx.toml exists).")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Format:")
	fmt.Fprintln(w, "  json   {profiles:{default:{stages:[...], timeout, recover_footer}, ...}, routes:[...]}")
	fmt.Fprintln(w, "  text   profile rows, then route rows in match order")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Example:")
	fmt.Fprintln(w, "  ktx config show --format json")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Related commands:")
	fmt.Fprintln(w, "  ktx plugin list  show all valid stage names (builtins + user plugins)")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Run 'ktx --help' for the top-level command list.")
}
