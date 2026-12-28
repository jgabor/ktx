package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	telemetryopencode "github.com/jgabor/ktx/internal/telemetry/opencode"
)

const opencodeVersionTimeout = 10 * time.Second

var opencodeVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// opencodeVersion returns the version agent reports, or "" when it reports
// none.
var opencodeVersion = func(agent string) string {
	ctx, cancel := context.WithTimeout(context.Background(), opencodeVersionTimeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, agent, "--version").Output()
	if err != nil {
		return ""
	}
	version := telemetryopencode.VersionFromCLI(string(output))
	if !opencodeVersionPattern.MatchString(version) {
		return ""
	}
	return version
}

// prepareOpencodeRun returns the arguments `ktx run` starts OpenCode with, and
// the version to label its model steps with, "" when ktx does not support
// their accounting.
//
// OpenCode 2 runs plugins in a server. A background service that is already
// running does not have this run's KTX_SESSION_ID, so its ktx plugin would
// compress and record the calls this wrapper records. A private server
// inherits the environment, and its plugin leaves the run to the wrapper.
func prepareOpencodeRun(agent string, args []string, stderr io.Writer) ([]string, string) {
	version := opencodeVersion(agent)
	if version == "" || strings.HasPrefix(version, "1.") {
		return args, telemetryopencode.RuntimeVersion
	}
	label := version
	if !telemetryopencode.SupportedVersion(version) {
		fmt.Fprintf(stderr, "ktx: warning: OpenCode %s is not supported (want a stable 2.x from %s); model steps are not recorded\n", version, telemetryopencode.MinimumVersion2)
		label = ""
	}
	if !startsOpencodeSession(args) {
		return args, label
	}
	switch {
	case hasFlag(args, "--standalone"):
	case hasFlag(args, "--server"):
		fmt.Fprintln(stderr, "ktx: warning: --server uses an OpenCode server ktx did not start; if it loads the ktx plugin, the plugin also handles this run's tool calls")
	default:
		fmt.Fprintln(stderr, "ktx: running OpenCode with --standalone, so this run has a server of its own")
		at := 0
		if len(args) > 0 && !strings.HasPrefix(args[0], "-") && isOpencodeSessionCommand(args[0]) {
			at = 1
		}
		args = slices.Insert(slices.Clone(args), at, "--standalone")
	}
	return args, label
}

func isOpencodeSessionCommand(name string) bool { return name == "run" || name == "mini" }

// startsOpencodeSession reports whether args start a session: `run`, `mini`, or
// the full interface, whose only argument is a folder. Other commands, such as
// `service`, manage OpenCode itself.
func startsOpencodeSession(args []string) bool {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") || isOpencodeSessionCommand(args[0]) {
		return true
	}
	info, err := os.Stat(args[0])
	return err == nil && info.IsDir()
}

// hasFlag reports whether args set the long flag name before any "--".
func hasFlag(args []string, name string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == name || strings.HasPrefix(arg, name+"=") {
			return true
		}
	}
	return false
}

func isOpencodeAgent(agent string) bool {
	return filepath.Base(agent) == telemetryopencode.Runtime
}
