package cli

import (
	"fmt"
	"io"
	"strings"
)

// negativeResults names every command that can do its job and still answer no,
// and says when. Each lists exit code 6 in its help.
var negativeResults = map[string]string{
	"bench compare":         "a side missed its target, or --preflight found the setup not eligible",
	"bench rank":            "a candidate's comparison missed its target",
	"bench run":             "--replay or --replay-file did not match its recorded evidence",
	"bench validate":        "the archive is not valid evidence, or a side missed its target",
	"doctor":                "a check failed",
	"optimize":              "the outcome is blocked or incomplete",
	"stats live-validation": "the report is blocked",
}

// reportNegativeResult tells the reader in one line that a check ran and
// answered no, and returns the exit code for it. The report on stdout stays
// as it is. next is an optional instruction.
func reportNegativeResult(stderr io.Writer, command, reason, next string) int {
	if strings.HasPrefix(next, "ktx ") {
		next = "run `" + next + "`"
	}
	if next != "" {
		next = " Next: " + next + "."
	}
	fmt.Fprintf(stderr, "ktx %s: check completed, result negative (exit %d): %s. This is not a command error.%s\n", command, ExitNegativeResult, reason, next)
	return ExitNegativeResult
}

// printExitCodes lists every exit code. negative says when the command exits 6.
func printExitCodes(w io.Writer, negative string) {
	fmt.Fprintln(w, "Exit codes:")
	fmt.Fprintln(w, "  0  completed")
	fmt.Fprintln(w, "  1  usage error")
	fmt.Fprintln(w, "  2  not found")
	fmt.Fprintln(w, "  3  conflict with something already stored or in use")
	fmt.Fprintln(w, "  4  internal error, or a dependency is missing or failed")
	fmt.Fprintln(w, "  5  the database schema is newer than this binary")
	fmt.Fprintf(w, "  6  check completed, result negative: %s\n", negative)
}
