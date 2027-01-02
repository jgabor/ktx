package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jgabor/ktx/internal/benchcontract"
	"github.com/jgabor/ktx/internal/telemetry/opencode"
	"github.com/jgabor/ktx/internal/testjs"
)

// The OpenCode package lives in plugins/opencode, and ktx never installs or
// generates it from the binary. The binary carries one copy of the server
// target, for the benchmarks to compare with their image and to keep with their
// results. These checks keep it to that, and keep the values the plugins share
// with the binary equal on both sides.

const opencodePackageManifestPath = "../../plugins/opencode/package.json"

// checkPluginPackages reports a package in the plugins folder that the binary
// links, other than the server target's, and any importer of that one other than
// the benchmark data.
func checkPluginPackages(root string, imports map[string][]string) error {
	pluginsDir := filepath.Join(root, "plugins")
	server := filepath.Join(pluginsDir, "opencode")
	var problems []error
	for dir, imported := range imports {
		if relative, err := filepath.Rel(pluginsDir, dir); dir != server && err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			problems = append(problems, fmt.Errorf("the ktx binary links %s, which can embed a plugin source", dir))
		}
		if slices.Contains(imported, "github.com/jgabor/ktx/plugins/opencode") && dir != filepath.Join(root, "tools", "bench") {
			problems = append(problems, fmt.Errorf("%s uses the plugin source that only the benchmarks may read", dir))
		}
	}
	return errors.Join(problems...)
}

// opencodePluginOnlyMarkers are lines of the OpenCode package's server target
// that no ktx Go source needs.
var opencodePluginOnlyMarkers = []string{
	"emittedSchemaKeys",
	"runOrdinaryProcess",
	"requiredEnvelope",
}

// checkSourcesCarryNoPlugin reports a source or embedded file of the binary
// that holds plugin code, such as the server target pasted in as a string. The
// server target itself is the one exception.
func checkSourcesCarryNoPlugin(files map[string]string) error {
	var problems []error
	for name, content := range files {
		if strings.HasSuffix(name, filepath.Join("plugins", "opencode", "server.ts")) {
			continue
		}
		for _, marker := range opencodePluginOnlyMarkers {
			if strings.Contains(content, marker) {
				problems = append(problems, fmt.Errorf("%s carries OpenCode plugin code (%q)", name, marker))
			}
		}
	}
	return errors.Join(problems...)
}

func TestBinaryCarriesThePluginOnlyForBenchmarks(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	list := exec.Command("go", "list", "-deps", "-f", "{{.Dir}}\t{{join .Imports \" \"}}\t{{join .GoFiles \"\\t\"}}\t{{join .EmbedFiles \"\\t\"}}", "./cmd/ktx")
	list.Dir = root
	output, err := list.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	imports := map[string][]string{}
	files := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		fields := strings.Split(line, "\t")
		dir := fields[0]
		if relative, err := filepath.Rel(root, dir); err != nil || strings.HasPrefix(relative, "..") {
			continue
		}
		imports[dir] = strings.Fields(fields[1])
		for _, name := range fields[2:] {
			if name == "" {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			files[filepath.Join(dir, name)] = string(data)
		}
	}
	server := filepath.Join(root, "plugins", "opencode", "server.ts")
	if files[server] == "" || files[filepath.Join(root, "internal", "cli", "init_opencode.go")] == "" {
		t.Fatalf("go list did not report the binary's packages and files: %q", output)
	}
	for name := range files {
		if filepath.Dir(name) == filepath.Dir(server) && name != server && filepath.Base(name) != "embed.go" {
			t.Errorf("the binary carries %s", name)
		}
	}
	if err := checkPluginPackages(root, imports); err != nil {
		t.Fatal(err)
	}
	if err := checkSourcesCarryNoPlugin(files); err != nil {
		t.Fatal(err)
	}
	for _, changed := range []map[string][]string{
		{filepath.Join(root, "plugins"): nil},
		{filepath.Join(root, "internal", "opencodeplugin"): {"github.com/jgabor/ktx/plugins/opencode"}},
	} {
		if err := checkPluginPackages(root, changed); err == nil {
			t.Errorf("packages %v were accepted", changed)
		}
	}

	// The markers must stay in the plugin, and the plugin pasted into a source
	// as a string must fail.
	for _, marker := range opencodePluginOnlyMarkers {
		if !strings.Contains(files[server], marker) {
			t.Fatalf("the OpenCode server target no longer contains %q", marker)
		}
	}
	pasted := "package cli\n\nvar opencodePlugin = " + strconv.Quote(files[server]) + "\n"
	if err := checkSourcesCarryNoPlugin(map[string]string{"pasted.go": pasted}); err == nil {
		t.Fatal("a source carrying the OpenCode plugin as a string was accepted")
	}
}

// The plugin and the collector read the variables the benchmark runner sets.
func TestPluginsReadTheBenchmarkEnvironment(t *testing.T) {
	collector, err := os.ReadFile("../../" + benchcontract.PluginSources["collector.ts"])
	if err != nil {
		t.Fatal(err)
	}
	for name, source := range map[string]string{"server.ts": testjs.OpenCodeServer(t), "collector.ts": string(collector)} {
		variables := []string{benchcontract.SessionEnv, benchcontract.IntervalEnv}
		if name == "collector.ts" {
			variables = append(variables, benchcontract.ContractEnv)
		}
		for _, variable := range variables {
			if !strings.Contains(source, "process.env."+variable) {
				t.Errorf("%s does not read %s", name, variable)
			}
		}
	}
}

// checkOpencodePackageEngines requires the package to claim exactly the
// OpenCode 2 releases ktx supports, and to depend on no package from the
// OpenCode 1 plugin SDK.
func checkOpencodePackageEngines(manifest []byte) error {
	var pkg struct {
		Engines              map[string]string `json:"engines"`
		Dependencies         map[string]string `json:"dependencies"`
		DevDependencies      map[string]string `json:"devDependencies"`
		PeerDependencies     map[string]string `json:"peerDependencies"`
		OptionalDependencies map[string]string `json:"optionalDependencies"`
	}
	if err := json.Unmarshal(manifest, &pkg); err != nil {
		return err
	}
	var problems []error
	if got, want := pkg.Engines["opencode"], ">="+opencode.MinimumVersion2+" <3"; got != want {
		problems = append(problems, fmt.Errorf("engines.opencode = %q, want %q", got, want))
	}
	for _, deps := range []map[string]string{pkg.Dependencies, pkg.DevDependencies, pkg.PeerDependencies, pkg.OptionalDependencies} {
		for name := range deps {
			if strings.HasPrefix(name, "@opencode-ai/") {
				problems = append(problems, fmt.Errorf("package depends on %s", name))
			}
		}
	}
	return errors.Join(problems...)
}

func TestOpencodePackageClaimsOnlyTheSupportedLine(t *testing.T) {
	manifest, err := os.ReadFile(opencodePackageManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkOpencodePackageEngines(manifest); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, from, to string }{
		{"later major line", ` <3"`, ` <4"`},
		{"OpenCode 1 plugin SDK", `"devDependencies": {`, `"devDependencies": {"@opencode-ai/plugin": "1.18.5",`},
		{"other lower bound", `">=` + opencode.MinimumVersion2, `">=2.0.0`},
	} {
		t.Run(test.name, func(t *testing.T) {
			if !bytes.Contains(manifest, []byte(test.from)) {
				t.Fatalf("manifest lacks %q", test.from)
			}
			changed := bytes.Replace(manifest, []byte(test.from), []byte(test.to), 1)
			if err := checkOpencodePackageEngines(changed); err == nil {
				t.Fatal("a manifest claiming more than the supported line was accepted")
			}
		})
	}
}

// The package labels nothing itself: it sends OpenCode's version and requires
// ktx to acknowledge the same one.
func TestOpencodePackageSharesTheTelemetryContract(t *testing.T) {
	source := testjs.OpenCodeServer(t)
	for _, want := range []string{
		`ack?.schema !== "` + telemetryAckSchema + `"`,
		`observation.runtime !== "` + opencode.Runtime + `" || observation.runtime_version !== expected.opencode_version`,
	} {
		if strings.Count(source, want) != 1 {
			t.Errorf("OpenCode package source lacks %q", want)
		}
	}
}
