package benchcontract

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// PluginPackage is the name of the OpenCode package in the benchmark image:
	// the published ktx server plugin with the event collector around it.
	PluginPackage = "@jgabor/ktx-bench"
	// PluginInstallDir is where the benchmark image places the package.
	PluginInstallDir = "/opt/ktx/opencode-plugin"
	// PluginSpec is the only OpenCode plugin spec the benchmark image registers.
	PluginSpec = PluginInstallDir
	// PluginCommitFile records the commit the image copied the package from.
	PluginCommitFile = "/opt/ktx/opencode-plugin.commit"
)

// PluginSources maps each package file the benchmark image installs to its
// path in the repository. The server plugin is the one users install.
var PluginSources = map[string]string{
	"collector.ts": "tools/bench/opencode-plugin/collector.ts",
	"package.json": "tools/bench/opencode-plugin/package.json",
	"server.ts":    "plugins/opencode/server.ts",
}

// PluginFiles returns the package's file names in byte order.
func PluginFiles() []string { return slices.Sorted(maps.Keys(PluginSources)) }

// PluginSourceSHA256 returns the package content hash of a checkout.
func PluginSourceSHA256(root string) (string, error) {
	digests := make(map[string]string, len(PluginSources))
	for name, source := range PluginSources {
		digest, err := pluginFileSHA256(filepath.Join(root, filepath.FromSlash(source)))
		if err != nil {
			return "", err
		}
		digests[name] = digest
	}
	return PluginListingSHA256(digests)
}

// PluginFilesSHA256 returns the package content hash of the named regular
// files under root. See PluginListingSHA256 for the definition.
func PluginFilesSHA256(root string, names []string) (string, error) {
	digests := make(map[string]string, len(names))
	for _, name := range names {
		if _, duplicate := digests[name]; duplicate {
			return "", fmt.Errorf("plugin package lists %s twice", name)
		}
		if err := checkPluginFileName(name); err != nil {
			return "", err
		}
		digest, err := pluginFileSHA256(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			return "", err
		}
		digests[name] = digest
	}
	return PluginListingSHA256(digests)
}

func pluginFileSHA256(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("plugin package file %s is not a regular file", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

// PluginListingSHA256 returns the package content hash from each file's
// lowercase hex SHA-256, keyed by slash-separated relative path. The hash is
// the SHA-256 of a sha256sum-style listing: one line per file in byte order
// of its path, each the file digest, two spaces, the path, and a newline. It
// equals `sha256sum * | sha256sum` run in the folder.
func PluginListingSHA256(digests map[string]string) (string, error) {
	if len(digests) == 0 {
		return "", errors.New("plugin package has no files")
	}
	names := make([]string, 0, len(digests))
	for name, digest := range digests {
		if err := checkPluginFileName(name); err != nil {
			return "", err
		}
		if len(digest) != 64 || strings.Trim(digest, "0123456789abcdef") != "" {
			return "", fmt.Errorf("plugin package file %s has an invalid digest", name)
		}
		names = append(names, name)
	}
	slices.Sort(names)
	listing := sha256.New()
	for _, name := range names {
		fmt.Fprintf(listing, "%s  %s\n", digests[name], name)
	}
	return hex.EncodeToString(listing.Sum(nil)), nil
}

func checkPluginFileName(name string) error {
	if name == "" || strings.ContainsAny(name, "\n\\") || !filepath.IsLocal(filepath.FromSlash(name)) {
		return fmt.Errorf("plugin package file name %q is not a local slash-separated path", name)
	}
	return nil
}

// PluginDirSHA256 hashes every file of an installed package folder with the
// PluginFilesSHA256 definition. Extra files change the hash; subdirectories,
// symlinks, and other non-regular entries are rejected.
func PluginDirSHA256(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			return "", fmt.Errorf("plugin folder entry %s is not a regular file", entry.Name())
		}
		names = append(names, entry.Name())
	}
	return PluginFilesSHA256(dir, names)
}
