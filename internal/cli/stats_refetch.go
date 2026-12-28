package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	dbpkg "github.com/jgabor/ktx/internal/db"
	"github.com/jgabor/ktx/internal/refetch"
)

const (
	statsRefetchSchemaVersion = 1
	statsRefetchGroupLimit    = 100
)

// statsRefetchLimits is printed by the help, the JSON output, and the text
// output, so no reader sees the figures without them.
var statsRefetchLimits = []string{
	fmt.Sprintf("All figures are estimates. ktx compares whole lines and ignores lines shorter than %d characters.", refetch.MinLineCharacters),
	"Only outputs ktx recorded are searched. On Claude Code that is Bash only, so text read again with the Read tool is missed.",
	"Extra model turns spent on fetching are not counted. Real net savings are therefore probably lower.",
	fmt.Sprintf("A session is one agent process. Subagents and conversations that share it also share the %d searched outputs.", refetch.Lookahead),
	"Fetching a whole output again also repeats its delivered lines and raises the baseline, so net_after_baseline can be too high.",
}

type statsRefetch struct {
	SchemaVersion int                     `json:"schema_version"`
	GeneratedAt   string                  `json:"generated_at"`
	Window        statsSummaryWindow      `json:"window"`
	Method        statsRefetchMethod      `json:"method"`
	Limits        []string                `json:"limits"`
	Calls         statsSummaryCalls       `json:"calls"`
	Totals        statsRefetchTotals      `json:"totals"`
	ByProfile     statsRefetchProfileList `json:"by_profile"`
	ByCommand     statsRefetchCommandList `json:"by_command"`
}

type statsRefetchMethod struct {
	LookaheadOutputs      int `json:"lookahead_outputs"`
	MinimumLineCharacters int `json:"minimum_line_characters"`
}

// statsRefetchTotals splits gross savings into the part that could be checked
// against later outputs and the part that could not.
type statsRefetchTotals struct {
	CompressedCalls     int                    `json:"compressed_calls"`
	GrossSavedEstimated int                    `json:"gross_saved_estimated"`
	Checked             statsRefetchChecked    `json:"checked"`
	NotChecked          statsRefetchNotChecked `json:"not_checked"`
}

type statsRefetchChecked struct {
	statsRefetchSavings
	RefetchedEstimated        *int                  `json:"refetched_estimated"`
	NetEstimated              *int                  `json:"net_estimated"`
	NetAfterBaselineEstimated *int                  `json:"net_after_baseline_estimated"`
	OmittedLines              statsRefetchLines     `json:"omitted_lines"`
	BaselineLines             statsRefetchLines     `json:"baseline_lines"`
	Lookahead                 statsRefetchLookahead `json:"lookahead"`
}

type statsRefetchLines struct {
	Total       int      `json:"total"`
	Returned    int      `json:"returned"`
	ReturnedPct *float64 `json:"returned_pct"`
}

// statsRefetchLookahead covers checked calls with missing lines; a call that
// lost only formatting needs no later outputs.
type statsRefetchLookahead struct {
	CompleteCalls   int      `json:"complete_calls"`
	IncompleteCalls int      `json:"incomplete_calls"`
	ExpectedOutputs int      `json:"expected_outputs"`
	SearchedOutputs int      `json:"searched_outputs"`
	CoveragePct     *float64 `json:"coverage_pct"`
}

type statsRefetchNotChecked struct {
	statsRefetchSavings
	NoLaterOutput  statsRefetchSavings `json:"no_later_output"`
	Rewritten      statsRefetchSavings `json:"rewritten"`
	ShortLinesOnly statsRefetchSavings `json:"short_lines_only"`
}

type statsRefetchSavings struct {
	Calls               int `json:"calls"`
	GrossSavedEstimated int `json:"gross_saved_estimated"`
}

type statsRefetchListSize struct {
	GroupLimit            int `json:"group_limit"`
	DistinctGroups        int `json:"distinct_groups"`
	OmittedDistinctGroups int `json:"omitted_distinct_groups"`
}

type statsRefetchProfileList struct {
	statsRefetchListSize
	Groups []statsRefetchProfile `json:"groups"`
	Other  statsRefetchTotals    `json:"other"`
}

type statsRefetchProfile struct {
	Profile *string `json:"profile"`
	statsRefetchTotals
}

type statsRefetchCommandList struct {
	statsRefetchListSize
	Groups []statsRefetchCommand `json:"groups"`
	Other  statsRefetchTotals    `json:"other"`
}

type statsRefetchCommand struct {
	Tool       string  `json:"tool"`
	Command    *string `json:"command"`
	Subcommand *string `json:"subcommand"`
	statsRefetchTotals
}

func (s *statsRefetchSavings) add(calls, gross int) {
	s.Calls += calls
	s.GrossSavedEstimated += gross
}

func (s *statsRefetchSavings) merge(other statsRefetchSavings) {
	s.add(other.Calls, other.GrossSavedEstimated)
}

// statsRefetchCount accumulates calls. Shares and net figures are derived only
// once every call of a group is counted.
type statsRefetchCount struct {
	totals    statsRefetchTotals
	refetched int
}

func (c *statsRefetchCount) add(gross int, trim *refetch.Trim) {
	c.totals.CompressedCalls++
	c.totals.GrossSavedEstimated += gross
	checked, not := &c.totals.Checked, &c.totals.NotChecked
	switch {
	case trim.Change == refetch.Rewritten:
		not.add(1, gross)
		not.Rewritten.add(1, gross)
	case trim.Change == refetch.ShortLinesCut:
		not.add(1, gross)
		not.ShortLinesOnly.add(1, gross)
	case trim.Change == refetch.FormattingOnly:
		checked.add(1, gross)
	case trim.LaterOutputs == 0:
		not.add(1, gross)
		not.NoLaterOutput.add(1, gross)
	default:
		checked.add(1, gross)
		c.refetched += estimatedTokens(trim.RefetchedCharacters)
		checked.OmittedLines.Total += trim.OmittedLines
		checked.OmittedLines.Returned += trim.OmittedReturned
		checked.BaselineLines.Total += trim.KeptLines
		checked.BaselineLines.Returned += trim.KeptReturned
		if trim.LaterOutputs == refetch.Lookahead {
			checked.Lookahead.CompleteCalls++
		} else {
			checked.Lookahead.IncompleteCalls++
		}
		checked.Lookahead.ExpectedOutputs += refetch.Lookahead
		checked.Lookahead.SearchedOutputs += trim.LaterOutputs
	}
}

func (c *statsRefetchCount) merge(other *statsRefetchCount) {
	c.refetched += other.refetched
	into, from := &c.totals, &other.totals
	into.CompressedCalls += from.CompressedCalls
	into.GrossSavedEstimated += from.GrossSavedEstimated
	into.Checked.merge(from.Checked.statsRefetchSavings)
	into.Checked.OmittedLines.Total += from.Checked.OmittedLines.Total
	into.Checked.OmittedLines.Returned += from.Checked.OmittedLines.Returned
	into.Checked.BaselineLines.Total += from.Checked.BaselineLines.Total
	into.Checked.BaselineLines.Returned += from.Checked.BaselineLines.Returned
	into.Checked.Lookahead.CompleteCalls += from.Checked.Lookahead.CompleteCalls
	into.Checked.Lookahead.IncompleteCalls += from.Checked.Lookahead.IncompleteCalls
	into.Checked.Lookahead.ExpectedOutputs += from.Checked.Lookahead.ExpectedOutputs
	into.Checked.Lookahead.SearchedOutputs += from.Checked.Lookahead.SearchedOutputs
	into.NotChecked.merge(from.NotChecked.statsRefetchSavings)
	into.NotChecked.NoLaterOutput.merge(from.NotChecked.NoLaterOutput)
	into.NotChecked.Rewritten.merge(from.NotChecked.Rewritten)
	into.NotChecked.ShortLinesOnly.merge(from.NotChecked.ShortLinesOnly)
}

// result derives the shares and net figures. Without checked calls the
// re-fetched and net figures stay null, because unknown is not zero.
func (c *statsRefetchCount) result() statsRefetchTotals {
	totals := c.totals
	checked := &totals.Checked
	checked.OmittedLines.ReturnedPct = statsRefetchPercent(checked.OmittedLines.Returned, checked.OmittedLines.Total)
	checked.BaselineLines.ReturnedPct = statsRefetchPercent(checked.BaselineLines.Returned, checked.BaselineLines.Total)
	checked.Lookahead.CoveragePct = statsRefetchPercent(checked.Lookahead.SearchedOutputs, checked.Lookahead.ExpectedOutputs)
	if checked.Calls == 0 {
		return totals
	}
	refetched, net := c.refetched, checked.GrossSavedEstimated-c.refetched
	checked.RefetchedEstimated, checked.NetEstimated = &refetched, &net

	omitted, baseline := checked.OmittedLines.ReturnedPct, checked.BaselineLines.ReturnedPct
	switch {
	case refetched == 0:
		checked.NetAfterBaselineEstimated = &net
	case omitted != nil && baseline != nil:
		// Cut lines that repeat no more often than delivered lines would
		// probably have repeated without the cut too.
		excess := max(0, *omitted-*baseline) / *omitted
		adjusted := checked.GrossSavedEstimated - int(math.Round(float64(refetched)*excess))
		checked.NetAfterBaselineEstimated = &adjusted
	}
	return totals
}

func statsRefetchPercent(part, whole int) *float64 {
	if whole == 0 {
		return nil
	}
	percent := float64(part) / float64(whole) * 100
	return &percent
}

type statsRefetchLabel struct{ tool, command, subcommand string }

// statsRefetchCounts holds the same calls in total, by profile, and by command.
type statsRefetchCounts struct {
	total     statsRefetchCount
	byProfile map[string]*statsRefetchCount
	byCommand map[statsRefetchLabel]*statsRefetchCount
}

// statsRefetchTrim is one compressed call whose later outputs are not all read.
type statsRefetchTrim struct {
	trim    *refetch.Trim
	gross   int
	profile string
	label   statsRefetchLabel
}

func (c *statsRefetchCounts) add(call statsRefetchTrim) {
	c.total.add(call.gross, call.trim)
	countFor(c.byProfile, call.profile).add(call.gross, call.trim)
	countFor(c.byCommand, call.label).add(call.gross, call.trim)
}

func countFor[K comparable](counts map[K]*statsRefetchCount, key K) *statsRefetchCount {
	if counts[key] == nil {
		counts[key] = &statsRefetchCount{}
	}
	return counts[key]
}

// countStatsRefetch reads one session after another, so only the calls still
// being followed in one session are in memory.
func countStatsRefetch(db *dbpkg.DB, calls []dbpkg.RefetchCall) (*statsRefetchCounts, error) {
	counts := &statsRefetchCounts{byProfile: map[string]*statsRefetchCount{}, byCommand: map[statsRefetchLabel]*statsRefetchCount{}}
	needed, skipped := statsRefetchReads(calls)

	var sessionID string
	var session refetch.Session
	var followed []statsRefetchTrim
	finish := func() {
		for _, call := range followed {
			counts.add(call)
		}
		session, followed = refetch.Session{}, nil
	}
	next := 0
	err := db.RefetchTexts(needed, func(call dbpkg.RefetchCall, text dbpkg.RefetchText) {
		if call.SessionID != sessionID {
			finish()
			sessionID = call.SessionID
		}
		for range skipped[next] {
			session.Skip()
		}
		next++
		session.Observe(text.Delivered)
		if !call.Compressed() {
			return
		}
		command, subcommand := statsReportingDimensions(text.Input)
		trim := refetch.Compare(text.Original, text.Delivered)
		session.Add(trim)
		followed = append(followed, statsRefetchTrim{
			trim:    trim,
			gross:   estimatedTokens(text.RawChars) - estimatedTokens(text.DeliveredChars),
			profile: text.Profile,
			label:   statsRefetchLabel{tool: text.Tool, command: command, subcommand: subcommand},
		})
	})
	finish()
	return counts, err
}

// statsRefetchReads orders calls by session and keeps those whose text matters:
// compressed calls, and outputs that follow one closely enough to be searched.
// skipped[i] counts the outputs of unknown content just before needed[i].
func statsRefetchReads(calls []dbpkg.RefetchCall) (needed []dbpkg.RefetchCall, skipped []int) {
	sort.SliceStable(calls, func(i, j int) bool { return calls[i].SessionID < calls[j].SessionID })
	watch, unknown := 0, 0
	for i, call := range calls {
		if i == 0 || call.SessionID != calls[i-1].SessionID {
			watch, unknown = 0, 0
		}
		searched := watch > 0
		watch--
		if call.ReplacedByRuntime {
			unknown++
			continue
		}
		if call.Compressed() {
			watch = refetch.Lookahead
		} else if !searched {
			continue
		}
		needed, skipped = append(needed, call), append(skipped, unknown)
		unknown = 0
	}
	return needed, skipped
}

func statsRefetchLogic(args []string, format string, window time.Duration, now time.Time, db *dbpkg.DB, stdout io.Writer) (any, error) {
	showHelp, err := validateStatsWindowCommand("ktx stats refetch", args, format, window, stdout, printStatsRefetchHelp)
	if err != nil || showHelp {
		return nil, err
	}

	now = now.UTC()
	// Reads reopen the database between batches. Their errors stay wrapped so the
	// dispatcher can still recognize a busy or newer database.
	calls, err := db.RefetchCalls(now.Add(-window), now)
	if err != nil {
		return nil, fmt.Errorf("ktx stats refetch: %w", err)
	}
	report := statsRefetch{
		SchemaVersion: statsRefetchSchemaVersion,
		GeneratedAt:   now.Format(time.RFC3339Nano),
		Method:        statsRefetchMethod{LookaheadOutputs: refetch.Lookahead, MinimumLineCharacters: refetch.MinLineCharacters},
		Limits:        statsRefetchLimits,
	}
	report.Window, _, _, _ = aggregateStatsWindow(nil, window, now)
	for _, call := range calls {
		report.Calls.TotalWithOutput++
		if call.ArtifactID != "" {
			report.Calls.WithCompressedArtifact++
		}
		if call.ReplacedByRuntime {
			report.Calls.ReplacedByRuntime++
		}
	}
	counts, err := countStatsRefetch(db, calls)
	if err != nil {
		return nil, fmt.Errorf("ktx stats refetch: %w", err)
	}
	report.Totals = counts.total.result()
	report.ByProfile = statsRefetchProfiles(counts.byProfile)
	report.ByCommand = statsRefetchCommands(counts.byCommand)

	if format == FormatText {
		printStatsRefetchText(stdout, report)
	} else {
		_ = json.NewEncoder(stdout).Encode(report)
	}
	return nil, nil
}

// rankStatsRefetch orders keys by gross savings, then label, and merges the
// groups beyond the limit into other.
func rankStatsRefetch[K comparable](counts map[K]*statsRefetchCount, label func(K) string) ([]K, statsRefetchListSize, statsRefetchTotals) {
	keys := make([]K, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		left, right := counts[keys[i]].totals.GrossSavedEstimated, counts[keys[j]].totals.GrossSavedEstimated
		if left != right {
			return left > right
		}
		return label(keys[i]) < label(keys[j])
	})
	shown := min(len(keys), statsRefetchGroupLimit)
	var other statsRefetchCount
	for _, key := range keys[shown:] {
		other.merge(counts[key])
	}
	size := statsRefetchListSize{GroupLimit: statsRefetchGroupLimit, DistinctGroups: len(keys), OmittedDistinctGroups: len(keys) - shown}
	return keys[:shown], size, other.result()
}

func statsRefetchProfiles(counts map[string]*statsRefetchCount) statsRefetchProfileList {
	keys, size, other := rankStatsRefetch(counts, func(profile string) string { return profile })
	list := statsRefetchProfileList{statsRefetchListSize: size, Groups: make([]statsRefetchProfile, 0, len(keys)), Other: other}
	for _, profile := range keys {
		list.Groups = append(list.Groups, statsRefetchProfile{Profile: optionalStatsBreakdownString(profile), statsRefetchTotals: counts[profile].result()})
	}
	return list
}

func statsRefetchCommands(counts map[statsRefetchLabel]*statsRefetchCount) statsRefetchCommandList {
	keys, size, other := rankStatsRefetch(counts, func(label statsRefetchLabel) string {
		return strings.Join([]string{label.tool, label.command, label.subcommand}, "\x00")
	})
	list := statsRefetchCommandList{statsRefetchListSize: size, Groups: make([]statsRefetchCommand, 0, len(keys)), Other: other}
	for _, label := range keys {
		list.Groups = append(list.Groups, statsRefetchCommand{
			Tool: label.tool, Command: optionalStatsBreakdownString(label.command), Subcommand: optionalStatsBreakdownString(label.subcommand),
			statsRefetchTotals: counts[label].result(),
		})
	}
	return list
}

func printStatsRefetchText(w io.Writer, report statsRefetch) {
	const heading = "COMPRESSED\tGROSS_SAVED\tCHECKED\tCHECKED_GROSS\tREFETCHED\tNET\tNET_AFTER_BASELINE\tOMITTED_BACK_PCT\tBASELINE_BACK_PCT\tLOOKAHEAD_PCT\tNOT_CHECKED\tNOT_CHECKED_GROSS"
	table := func(rows func(tw io.Writer)) {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		rows(tw)
		tw.Flush() //nolint:errcheck // best-effort formatting; errors are not actionable
		fmt.Fprintln(w)
	}

	table(func(tw io.Writer) {
		fmt.Fprintln(tw, "WINDOW_FROM\tWINDOW_TO\tCALLS\tREPLACED\t"+heading)
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%s\n", report.Window.From, report.Window.To, report.Calls.TotalWithOutput,
			report.Calls.ReplacedByRuntime, formatStatsRefetchTotals(report.Totals))
	})
	table(func(tw io.Writer) {
		fmt.Fprintln(tw, "NOT_CHECKED_REASON\tCALLS\tGROSS_SAVED")
		for _, reason := range []struct {
			name    string
			savings statsRefetchSavings
		}{
			{"no_later_output", report.Totals.NotChecked.NoLaterOutput},
			{"rewritten", report.Totals.NotChecked.Rewritten},
			{"short_lines_only", report.Totals.NotChecked.ShortLinesOnly},
		} {
			fmt.Fprintf(tw, "%s\t%d\t%d\n", reason.name, reason.savings.Calls, reason.savings.GrossSavedEstimated)
		}
	})
	table(func(tw io.Writer) {
		fmt.Fprintln(tw, "PROFILE\t"+heading)
		for _, group := range report.ByProfile.Groups {
			fmt.Fprintf(tw, "%s\t%s\n", formatStatsBreakdownOptional(group.Profile), formatStatsRefetchTotals(group.statsRefetchTotals))
		}
		if report.ByProfile.OmittedDistinctGroups > 0 {
			fmt.Fprintf(tw, "other\t%s\n", formatStatsRefetchTotals(report.ByProfile.Other))
		}
	})
	table(func(tw io.Writer) {
		fmt.Fprintln(tw, "TOOL\tCOMMAND\tSUBCOMMAND\t"+heading)
		for _, group := range report.ByCommand.Groups {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", group.Tool, formatStatsBreakdownOptional(group.Command),
				formatStatsBreakdownOptional(group.Subcommand), formatStatsRefetchTotals(group.statsRefetchTotals))
		}
		if report.ByCommand.OmittedDistinctGroups > 0 {
			fmt.Fprintf(tw, "other\t-\t-\t%s\n", formatStatsRefetchTotals(report.ByCommand.Other))
		}
	})
	printStatsRefetchLimits(w)
}

func formatStatsRefetchTotals(totals statsRefetchTotals) string {
	optional := func(value *int) string {
		if value == nil {
			return "-"
		}
		return strconv.Itoa(*value)
	}
	checked := totals.Checked
	return strings.Join([]string{
		strconv.Itoa(totals.CompressedCalls), strconv.Itoa(totals.GrossSavedEstimated),
		strconv.Itoa(checked.Calls), strconv.Itoa(checked.GrossSavedEstimated),
		optional(checked.RefetchedEstimated), optional(checked.NetEstimated), optional(checked.NetAfterBaselineEstimated),
		formatStatsPercent(checked.OmittedLines.ReturnedPct), formatStatsPercent(checked.BaselineLines.ReturnedPct),
		formatStatsPercent(checked.Lookahead.CoveragePct),
		strconv.Itoa(totals.NotChecked.Calls), strconv.Itoa(totals.NotChecked.GrossSavedEstimated),
	}, "\t")
}

func printStatsRefetchLimits(w io.Writer) {
	fmt.Fprintln(w, "Limits:")
	for _, limit := range statsRefetchLimits {
		fmt.Fprintf(w, "  %s\n", limit)
	}
}

func printStatsRefetchHelp(w io.Writer) {
	fmt.Fprintln(w, "ktx stats refetch — estimated savings after agents fetch cut output again")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage: ktx stats refetch [--window DURATION] [--format text|json]")
	fmt.Fprintln(w)
	fmt.Fprintf(w, "For each compressed call, finds the lines ktx cut and looks for them in the next\n%d recorded outputs of the same session, as the agent received them. Later calls\n", refetch.Lookahead)
	fmt.Fprintln(w, "can use any command, such as sed or cat, not only ktx read.")
	fmt.Fprintln(w, "ANSI codes and one leading line number are ignored when lines are compared.")
	fmt.Fprintln(w, "Each later line counts once, for the most recent call still missing it.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Calls need non-NULL output and an RFC3339 timestamp in the inclusive")
	fmt.Fprintln(w, "[now-window, now] interval. Later outputs must also fall in that window.")
	fmt.Fprintln(w, "Each call uses its earliest retained compressed artifact; equal timestamps use")
	fmt.Fprintln(w, "the lexicographically smallest artifact ID.")
	fmt.Fprintln(w, "Calls whose output the runtime replaced before the model saw it are left out;")
	fmt.Fprintln(w, "as later outputs they are unknown and lower the lookahead coverage.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "gross_saved is raw minus delivered tokens and equals the difference in")
	fmt.Fprintln(w, "'ktx stats breakdown' for the same window. It splits into two parts:")
	fmt.Fprintln(w, "  checked      refetched is the size of the cut lines that came back.")
	fmt.Fprintln(w, "               net is checked gross savings minus refetched.")
	fmt.Fprintln(w, "  not checked  no_later_output, rewritten (stages changed the text of lines), or")
	fmt.Fprintln(w, "               short_lines_only. What came back is unknown, never counted as zero.")
	fmt.Fprintln(w, "The baseline is the share of delivered lines from the same outputs that came")
	fmt.Fprintln(w, "back. net_after_baseline does not charge for repeats up to that share.")
	fmt.Fprintf(w, "Calls with fewer than %d known later outputs count as incomplete lookahead.\n", refetch.Lookahead)
	fmt.Fprintln(w)
	printStatsRefetchLimits(w)
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Flags:")
	fmt.Fprintln(w, "  --window DURATION  positive Go duration (default 30m); use 24h or more for useful coverage")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Output format:")
	fmt.Fprintf(w, "  json (default)  schema_version %d JSON object\n", statsRefetchSchemaVersion)
	fmt.Fprintln(w, "  text            the same totals, profile, and command figures; no separate schema version")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Database path: KTX_DB env or $XDG_DATA_HOME/ktx/ktx.db (see 'ktx db path').")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Use --format text when you only need to read the result; it is usually shorter.")
}
