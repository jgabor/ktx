package experiment

import (
	"errors"
	"fmt"

	"github.com/jgabor/ktx/internal/benchcontract"
	"github.com/jgabor/ktx/internal/version"
)

// Values of OpenCodePluginMetadata.CheckedAgainst.
const (
	checkedAgainstRelease = "ktx_release"
	checkedAgainstCommit  = "ktx_commit"
)

// BinarySource is what a benchmark image must match when there is no checkout
// to compare it with: the running ktx binary's source and its copy of the
// plugin files the image installs.
type BinarySource struct {
	version.Source
	PluginFiles map[string][]byte
}

// checkedAgainst names the identity an image is compared with, or "" for a
// checkout.
func (binary *BinarySource) checkedAgainst() string {
	switch {
	case binary == nil:
		return ""
	case binary.Release != "":
		return checkedAgainstRelease
	default:
		return checkedAgainstCommit
	}
}

func (binary *BinarySource) pluginSource() (pluginSource, error) {
	const rebuild = "Install a release with `go install github.com/jgabor/ktx/cmd/ktx@latest`, or run `go install ./cmd/ktx` in a ktx checkout without changes. Then run this command again; it says how to build the matching image if you need one"
	if binary.Release == "" && !validCommit(binary.Commit) {
		return pluginSource{}, errors.New("this ktx records no release or commit to compare the image with (`mage build` and `mage install` leave it out). " + rebuild)
	}
	if binary.Release == "" && binary.Modified {
		return pluginSource{}, fmt.Errorf("this ktx was built from commit %s with changes, so no image can match it. %s", binary.Commit, rebuild)
	}
	digests := make(map[string]string, len(binary.PluginFiles))
	for name, data := range binary.PluginFiles {
		digests[name] = sha256Bytes(data)
	}
	digest, err := benchcontract.PluginListingSHA256(digests)
	if err != nil {
		return pluginSource{}, err
	}
	return pluginSource{commit: binary.Commit, sha256: digest}, nil
}

// mismatches names each image identity that differs from the binary.
func (binary *BinarySource) mismatches(source pluginSource, capabilities benchmarkCapabilities) []string {
	var reasons []string
	if binary.Release != "" {
		if capabilities.KTXVersion != binary.Release {
			reasons = append(reasons, "ktx_release_mismatch")
		}
	} else if capabilities.KTXCommit != binary.Commit {
		reasons = append(reasons, "plugin_commit_mismatch")
	}
	if capabilities.PluginSHA256 != source.sha256 {
		reasons = append(reasons, "plugin_hash_mismatch")
	}
	if capabilities.KTXCommitModified {
		reasons = append(reasons, "image_source_modified")
	}
	return reasons
}

// imageHelp says how to build an image that matches the binary.
func (binary *BinarySource) imageHelp(image string) string {
	if binary.Release != "" {
		return fmt.Sprintf("This ktx is %[1]s. Build the matching image, then run this command again: `git clone --depth 1 --branch %[1]s https://github.com/jgabor/ktx ktx-%[1]s && docker build -f ktx-%[1]s/Dockerfile.benchmark -t %[2]s ktx-%[1]s`", binary.Release, image)
	}
	return fmt.Sprintf("This ktx was built from commit %s. In a ktx checkout of that commit without changes, build the matching image with `docker build -f Dockerfile.benchmark -t %s .`, then run this command again", binary.Commit, image)
}
