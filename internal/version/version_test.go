package version

import (
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func buildInfo(mainVersion string) func() (*debug.BuildInfo, bool) {
	return func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Path: "github.com/jgabor/ktx", Version: mainVersion}}, true
	}
}

func TestResolve(t *testing.T) {
	noBuildInfo := func() (*debug.BuildInfo, bool) { return nil, false }
	cases := []struct {
		name     string
		override string
		read     func() (*debug.BuildInfo, bool)
		want     string
	}{
		{"go install of a release tag", "", buildInfo("v1.2.0"), "v1.2.0"},
		{"go install of an untagged commit", "", buildInfo("v0.0.0-20261022101500-0123456789ab"), "v0.0.0-20261022101500-0123456789ab"},
		{"build without version control stamping", "", buildInfo("(devel)"), Dev},
		{"build with an empty module version", "", buildInfo(""), Dev},
		{"build without build info", "", noBuildInfo, Dev},
		{"ldflags override wins over a release", "1.0.0", buildInfo("v1.2.0"), "1.0.0"},
		{"ldflags override wins over a development build", "dev", buildInfo("(devel)"), "dev"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resolve(c.override, c.read); got != c.want {
				t.Fatalf("resolve(%q) = %q, want %q", c.override, got, c.want)
			}
		})
	}
}

func TestBuildSource(t *testing.T) {
	const commit = "0123456789abcdef0123456789abcdef01234567"
	build := func(version string, settings ...debug.BuildSetting) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) {
			return &debug.BuildInfo{Main: debug.Module{Version: version}, Settings: settings}, true
		}
	}
	revision := debug.BuildSetting{Key: "vcs.revision", Value: commit}
	modified := func(value string) debug.BuildSetting { return debug.BuildSetting{Key: "vcs.modified", Value: value} }
	for _, c := range []struct {
		name             string
		commit, modified string
		read             func() (*debug.BuildInfo, bool)
		want             Source
	}{
		{"installed release", "", "", build("v1.2.0"), Source{Release: "v1.2.0"}},
		{"installed prerelease", "", "", build("v1.2.0-rc.1"), Source{}},
		{"installed commit", "", "", build("v1.2.1-0.20261022101500-0123456789ab"), Source{}},
		{"clean checkout at a tag", "", "", build("v1.2.0", revision, modified("false")), Source{Commit: commit}},
		{"modified checkout", "", "", build("v1.2.0+dirty", revision, modified("true")), Source{Commit: commit, Modified: true}},
		{"no version control stamping", "", "", build("(devel)"), Source{}},
		{"stamped commit", commit, "false", build("(devel)"), Source{Commit: commit}},
		{"stamped modified commit", commit, "true", build("(devel)"), Source{Commit: commit, Modified: true}},
		{"no build info", "", "", func() (*debug.BuildInfo, bool) { return nil, false }, Source{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := buildSource(c.commit, c.modified, c.read); got != c.want {
				t.Fatalf("buildSource = %+v, want %+v", got, c.want)
			}
		})
	}
}

// TestBuiltBinaryVersion builds ktx the way local builds do and checks what
// `ktx --version` prints with and without an ldflags override.
func TestBuiltBinaryVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the ktx binary")
	}
	root := filepath.Clean(filepath.Join("..", ".."))
	dir := t.TempDir()
	for _, c := range []struct {
		name    string
		ldflags string
		want    string
	}{
		{"development build", "", Dev},
		{"ldflags override", "-X github.com/jgabor/ktx/internal/version.Version=1.0.0", "1.0.0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			binary := filepath.Join(dir, strings.ReplaceAll(c.name, " ", "-"))
			build := exec.Command("go", "build", "-buildvcs=false", "-ldflags", c.ldflags, "-o", binary, "./cmd/ktx")
			build.Dir = root
			if output, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build ktx: %v\n%s", err, output)
			}
			output, err := exec.Command(binary, "--version").Output()
			if err != nil {
				t.Fatalf("ktx --version: %v", err)
			}
			if got := strings.TrimSpace(string(output)); got != c.want {
				t.Fatalf("ktx --version = %q, want %q", got, c.want)
			}
		})
	}
}
