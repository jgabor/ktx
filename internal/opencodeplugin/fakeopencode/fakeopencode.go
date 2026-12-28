// Package fakeopencode answers `opencode` the way OpenCode 2.6 does, on real
// config files, for tests that must not run OpenCode.
package fakeopencode

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jgabor/ktx/internal/opencodeplugin"
)

// CLI edits the config of one global config folder.
type CLI struct {
	// Global is the global config folder.
	Global string
	// Version is what --version reports, OpenCode 2.6.7 when empty.
	Version string
	// Duplicate adds every new spec twice, as a broken install would.
	Duplicate bool
}

// Run answers `opencode --version` and `opencode plugin add <spec>`. It refuses
// a folder. An npm spec replaces an entry for the same package in the plugins
// list, and is appended to it otherwise; an entry in the plugin list of
// OpenCode 1 is not seen. It writes to opencode.json, or to opencode.jsonc when
// only that exists.
func (c CLI) Run(args []string) (string, error) {
	if len(args) == 1 && args[0] == "--version" {
		if c.Version == "" {
			return "opencode v2.6.7\n", nil
		}
		return c.Version + "\n", nil
	}
	if len(args) != 3 || args[0] != "plugin" || args[1] != "add" || strings.HasPrefix(args[2], "-") {
		return "", fmt.Errorf("unexpected call: %s", strings.Join(args, " "))
	}
	spec := args[2]
	if strings.HasPrefix(spec, "/") || strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "file:") {
		return "", fmt.Errorf("Plugin target must be an npm registry package or Git package specifier") //nolint:staticcheck // OpenCode's own text
	}
	file := filepath.Join(c.Global, "opencode.json")
	if _, err := os.Stat(file); err != nil {
		if _, err := os.Stat(file + "c"); err == nil {
			file += "c"
		}
	}
	config, err := opencodeplugin.ReadConfig(file)
	if err != nil {
		return "", err
	}
	if config.Plugins != nil {
		name := opencodeplugin.PackageName
		for _, element := range config.Plugins.Elements {
			if element.Spec == name || strings.HasPrefix(element.Spec, name+"@") {
				data := string(config.Data[:element.Start]) + `"` + spec + `"` + string(config.Data[element.End:])
				return "", os.WriteFile(file, []byte(data), 0o600)
			}
		}
	}
	if c.Duplicate {
		if err := opencodeplugin.AddEntry(file, spec); err != nil {
			return "", err
		}
	}
	return "", opencodeplugin.AddEntry(file, spec)
}
