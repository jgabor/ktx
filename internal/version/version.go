// Package version holds the ktx version string and, for builds that stamp
// it, the source commit.
//
// A build installed with `go install github.com/jgabor/ktx/cmd/ktx@vX.Y.Z`
// reports vX.Y.Z, read from Go build info. A build without a module version,
// such as `mage build` or a local build without version control stamping,
// reports Dev. A value set at build time takes precedence over both:
//
//	go build -ldflags "-X github.com/jgabor/ktx/internal/version.Version=1.0.0"
package version

import (
	"regexp"
	"runtime/debug"
)

// Dev is the version a build without a module version reports.
const Dev = "dev"

// Version is the ktx build version. An -ldflags "-X" value is set before init
// runs and is kept; otherwise init fills it from Go build info.
var Version = ""

// Commit is the source commit a build was made from, and CommitModified is
// "true" when that tree had changes. Only builds that stamp them with
// -ldflags "-X", such as the benchmark image, set them; otherwise both are
// empty.
var (
	Commit         = ""
	CommitModified = ""
)

func init() {
	Version = resolve(Version, debug.ReadBuildInfo)
}

// release matches an exact release version such as v1.2.3. Development builds,
// pseudo-versions, prereleases and builds with metadata do not match.
var release = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

// IsRelease reports whether a ktx version is an exact release.
func IsRelease(version string) bool { return release.MatchString(version) }

// Source says what a binary was built from: a release, or a commit and
// whether its tree had changes. A build that recorded neither has no source.
type Source struct {
	Release  string
	Commit   string
	Modified bool
}

// BuildSource returns the running binary's source.
func BuildSource() Source {
	return buildSource(Commit, CommitModified, debug.ReadBuildInfo)
}

// buildSource prefers a stamped commit, then the commit Go records for a build
// in a checkout. `go install ...@vX.Y.Z` builds a downloaded module, which has
// a version and no commit. It reads the version from build info, not Version,
// because -ldflags can set that to anything.
func buildSource(commit, modified string, readBuildInfo func() (*debug.BuildInfo, bool)) Source {
	if commit != "" {
		return Source{Commit: commit, Modified: modified != "false"}
	}
	info, ok := readBuildInfo()
	if !ok {
		return Source{}
	}
	var source Source
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			source.Commit = setting.Value
		case "vcs.modified":
			source.Modified = setting.Value != "false"
		}
	}
	if source.Commit == "" && IsRelease(info.Main.Version) {
		return Source{Release: info.Main.Version}
	}
	return source
}

// resolve returns override when set, else the main module version from build
// info, else Dev. Go reports "(devel)" for a main module it could not version.
func resolve(override string, readBuildInfo func() (*debug.BuildInfo, bool)) string {
	if override != "" {
		return override
	}
	if info, ok := readBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return Dev
}
