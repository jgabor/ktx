package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	dbpkg "github.com/jgabor/ktx/internal/db"
	"github.com/jgabor/ktx/internal/refetch"
)

var refetchStart = time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)

// refetchStep is one recorded call. A step with delivered text was compressed.
type refetchStep struct {
	session   string // default session when empty
	tool      string // bash when empty
	command   string
	output    string
	delivered string
	profile   string
	replaced  bool
}

// refetchLines are 28 characters each, or 7 estimated tokens.
func refetchLines(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "generated line of text %04d\n", i)
	}
	return b.String()
}

// refetchCut returns lines from..to as keep-ends:head:tail delivers them.
func refetchCut(from, to, head, tail int) string {
	return refetchLines(from, from+head-1) +
		fmt.Sprintf("[ktx: %d lines omitted]\n", to-from+1-head-tail) +
		refetchLines(to-tail+1, to)
}

func seedRefetchSteps(t *testing.T, db *dbpkg.DB, steps []refetchStep) {
	t.Helper()
	sessions := map[string]bool{}
	for i, step := range steps {
		if step.session == "" {
			step.session = "mainsessionaaaaa"
		}
		if step.tool == "" {
			step.tool = "bash"
		}
		at := refetchStart.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
		if !sessions[step.session] {
			sessions[step.session] = true
			if err := db.InsertSession(&dbpkg.Session{ID: step.session, Agent: "test", StartedAt: at, LastSeenAt: at}); err != nil {
				t.Fatal(err)
			}
		}
		input, err := json.Marshal(map[string]string{"command": step.command})
		if err != nil {
			t.Fatal(err)
		}
		id := fmt.Sprintf("call%012d", i)
		if err := db.PersistToolCall(&dbpkg.ToolCall{ID: id, SessionID: step.session, Tool: step.tool, Input: string(input), Output: step.output, Timestamp: at}); err != nil {
			t.Fatal(err)
		}
		disposition := &dbpkg.CompressionDisposition{SourceID: id, Profile: step.profile, Route: "matched", Disposition: dbpkg.CompressionDispositionIntentionalPassthrough, ObservedAt: at}
		if step.replaced {
			disposition.PassthroughReason = "runtime_replaced"
		}
		if step.delivered != "" {
			disposition.Disposition = dbpkg.CompressionDispositionArtifactPersisted
			disposition.ArtifactID = fmt.Sprintf("arti%012d", i)
			if err := db.InsertCompressed(&dbpkg.Compressed{ID: disposition.ArtifactID, SourceID: id, Output: step.delivered, ContentHash: dbpkg.ContentHash(step.delivered), Pipeline: "[]", Timestamp: at}); err != nil {
				t.Fatal(err)
			}
		}
		if step.profile != "" || step.replaced {
			if err := db.RecordCompressionDisposition(disposition); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func runRefetchReport(t *testing.T, db *dbpkg.DB) statsRefetch {
	t.Helper()
	var out bytes.Buffer
	if _, err := statsRefetchLogic(nil, FormatJSON, time.Hour, refetchStart.Add(30*time.Minute), db, &out); err != nil {
		t.Fatalf("statsRefetchLogic: %v", err)
	}
	var report statsRefetch
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("parse report: %v\n%s", err, out.String())
	}
	return report
}

func refetchOptional[V int | float64](value *V) any {
	if value == nil {
		return nil
	}
	return *value
}

func TestStatsRefetchEstimates(t *testing.T) {
	// 40 lines are 280 tokens; delivering 10 of them and a marker takes 76.
	trimmed := refetchStep{command: "cat notes.txt", output: refetchLines(1, 40), delivered: refetchCut(1, 40, 5, 5), profile: "tight"}
	const gross = 204
	fetch := func(from, to int) refetchStep {
		return refetchStep{command: "sed -n 1,99p notes.txt", output: refetchLines(from, to)}
	}
	unrelated := fetch(500, 510)

	type want struct {
		gross, checkedGross         int
		refetched, net, netBaseline any
		omittedPct, baselinePct     any
		complete, incomplete        int
		searched                    int
		notChecked                  statsRefetchNotChecked
	}
	notChecked := func(set func(*statsRefetchNotChecked), calls, gross int) statsRefetchNotChecked {
		var result statsRefetchNotChecked
		result.add(calls, gross)
		set(&result)
		return result
	}
	for _, test := range []struct {
		name  string
		steps []refetchStep
		want  want
	}{
		{
			name: "fetched again in full", steps: []refetchStep{trimmed, fetch(6, 35)},
			want: want{gross: gross, checkedGross: gross, refetched: 210, net: gross - 210, netBaseline: gross - 210, omittedPct: 100.0, baselinePct: 0.0, incomplete: 1, searched: 1},
		},
		{
			name: "fetched again in part", steps: []refetchStep{trimmed, unrelated, fetch(6, 14)},
			want: want{gross: gross, checkedGross: gross, refetched: 63, net: gross - 63, netBaseline: gross - 63, omittedPct: 30.0, baselinePct: 0.0, incomplete: 1, searched: 2},
		},
		{
			name: "never fetched again", steps: []refetchStep{trimmed, unrelated},
			want: want{gross: gross, checkedGross: gross, refetched: 0, net: gross, netBaseline: gross, omittedPct: 0.0, baselinePct: 0.0, incomplete: 1, searched: 1},
		},
		{
			name: "baseline of delivered lines that repeat", steps: []refetchStep{trimmed, fetch(3, 35)},
			// 30 of 30 cut lines and 3 of 10 delivered lines return, so 70% of
			// the re-fetched tokens are above the baseline.
			want: want{gross: gross, checkedGross: gross, refetched: 210, net: gross - 210, netBaseline: gross - 147, omittedPct: 100.0, baselinePct: 30.0, incomplete: 1, searched: 1},
		},
		{
			name: "one fetch after two trims of the same text", steps: []refetchStep{trimmed, trimmed, fetch(6, 35)},
			// The second trim repeats the 10 delivered lines of the first.
			want: want{gross: 2 * gross, checkedGross: 2 * gross, refetched: 210, net: 2*gross - 210, netBaseline: 2 * gross, omittedPct: 50.0, baselinePct: 50.0, incomplete: 2, searched: 3},
		},
		{
			name: "later output that was trimmed itself",
			// The later output holds all cut lines, but the agent received only
			// lines 6 to 11 of them.
			steps: []refetchStep{trimmed, {command: "cat notes.txt", output: refetchLines(1, 100), delivered: refetchCut(1, 100, 11, 10), profile: "tight"}},
			want: want{
				gross: gross + 547, checkedGross: gross, refetched: 42, net: gross - 42, netBaseline: gross, omittedPct: 20.0, baselinePct: 50.0, incomplete: 1, searched: 1,
				notChecked: notChecked(func(n *statsRefetchNotChecked) { n.NoLaterOutput.add(1, 547) }, 1, 547),
			},
		},
		{
			name: "complete lookahead", steps: append([]refetchStep{trimmed}, repeatRefetchStep(unrelated, refetch.Lookahead+3)...),
			want: want{gross: gross, checkedGross: gross, refetched: 0, net: gross, netBaseline: gross, omittedPct: 0.0, baselinePct: 0.0, complete: 1, searched: refetch.Lookahead},
		},
		{
			name: "no later output", steps: []refetchStep{trimmed},
			want: want{gross: gross, notChecked: notChecked(func(n *statsRefetchNotChecked) { n.NoLaterOutput.add(1, gross) }, 1, gross)},
		},
		{
			name: "fetched in another session", steps: []refetchStep{trimmed, {session: "othersessionbbbb", output: refetchLines(1, 40)}},
			want: want{gross: gross, notChecked: notChecked(func(n *statsRefetchNotChecked) { n.NoLaterOutput.add(1, gross) }, 1, gross)},
		},
		{
			name: "another session in between", steps: []refetchStep{trimmed, {session: "othersessionbbbb", output: refetchLines(1, 40)}, fetch(6, 14)},
			want: want{gross: gross, checkedGross: gross, refetched: 63, net: gross - 63, netBaseline: gross - 63, omittedPct: 30.0, baselinePct: 0.0, incomplete: 1, searched: 1},
		},
		{
			name: "later output replaced by the runtime", steps: []refetchStep{trimmed, {output: refetchLines(1, 40), replaced: true}},
			want: want{gross: gross, notChecked: notChecked(func(n *statsRefetchNotChecked) { n.NoLaterOutput.add(1, gross) }, 1, gross)},
		},
		{
			name: "rewritten lines", steps: []refetchStep{{output: refetchLines(1, 40), delivered: strings.ReplaceAll(refetchLines(1, 20), "generated", "made"), profile: "tight"}, fetch(1, 40)},
			want: want{gross: 280 - 115, notChecked: notChecked(func(n *statsRefetchNotChecked) { n.Rewritten.add(1, 165) }, 1, 165)},
		},
		{
			name: "only short lines cut", steps: []refetchStep{{output: strings.Repeat("ok\n", 40), delivered: "ok\n[ktx: 39 lines omitted]\n", profile: "tight"}, fetch(1, 40)},
			want: want{gross: 30 - 7, notChecked: notChecked(func(n *statsRefetchNotChecked) { n.ShortLinesOnly.add(1, 23) }, 1, 23)},
		},
		{
			name: "only formatting removed", steps: []refetchStep{{output: strings.ReplaceAll(refetchLines(1, 4), "\n", "\n\n\n\n\n"), delivered: refetchLines(1, 4), profile: "clean"}},
			want: want{gross: 4, checkedGross: 4, refetched: 0, net: 4, netBaseline: 4},
		},
		{
			name: "no compressed calls", steps: []refetchStep{unrelated},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := openMemoryDB(t)
			seedRefetchSteps(t, db, test.steps)
			totals := runRefetchReport(t, db).Totals
			checked := totals.Checked
			got := want{
				gross: totals.GrossSavedEstimated, checkedGross: checked.GrossSavedEstimated,
				refetched: refetchOptional(checked.RefetchedEstimated), net: refetchOptional(checked.NetEstimated), netBaseline: refetchOptional(checked.NetAfterBaselineEstimated),
				omittedPct: refetchOptional(checked.OmittedLines.ReturnedPct), baselinePct: refetchOptional(checked.BaselineLines.ReturnedPct),
				complete: checked.Lookahead.CompleteCalls, incomplete: checked.Lookahead.IncompleteCalls, searched: checked.Lookahead.SearchedOutputs,
				notChecked: totals.NotChecked,
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("got  %+v\nwant %+v", got, test.want)
			}
			if want := refetch.Lookahead * (checked.Lookahead.CompleteCalls + checked.Lookahead.IncompleteCalls); checked.Lookahead.ExpectedOutputs != want {
				t.Errorf("expected outputs = %d, want %d", checked.Lookahead.ExpectedOutputs, want)
			}
		})
	}
}

func repeatRefetchStep(step refetchStep, count int) []refetchStep {
	steps := make([]refetchStep, count)
	for i := range steps {
		steps[i] = step
	}
	return steps
}

func TestStatsRefetchEmptyWindow(t *testing.T) {
	db := openMemoryDB(t)
	seedRefetchSteps(t, db, []refetchStep{{output: refetchLines(1, 40), delivered: refetchCut(1, 40, 5, 5), profile: "tight"}, {output: refetchLines(1, 40)}})
	var out bytes.Buffer
	if _, err := statsRefetchLogic(nil, FormatJSON, time.Minute, refetchStart.Add(time.Hour), db, &out); err != nil {
		t.Fatal(err)
	}
	var report statsRefetch
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Calls != (statsSummaryCalls{}) || !reflect.DeepEqual(report.Totals, statsRefetchTotals{}) {
		t.Errorf("empty window calls=%+v totals=%+v, want zero counts and null estimates", report.Calls, report.Totals)
	}
	if !strings.Contains(out.String(), `"refetched_estimated":null,"net_estimated":null,"net_after_baseline_estimated":null`) ||
		!strings.Contains(out.String(), `"groups":[]`) {
		t.Errorf("empty window output = %s", out.String())
	}
}

// Gross savings must match the breakdown for every kind of call, and both
// groupings must add up to the totals.
func TestStatsRefetchReconcilesWithBreakdown(t *testing.T) {
	db := openMemoryDB(t)
	steps := []refetchStep{
		{command: "git log -5", output: strings.Repeat("ünïcödé text on a long line\n", 30), delivered: "ünïcödé text on a long line\n[ktx: 29 lines omitted]\n", profile: "git"},
		{command: "ls", output: refetchLines(1, 3)},
		{command: "cat big", output: refetchLines(1, 400), replaced: true},
		{command: "jq .", output: "{\n  \"key\": \"a json value\"\n}\n", delivered: `{"key":"a json value"}`, profile: "json"},
		{command: "cat explicit", output: refetchLines(1, 50), delivered: refetchCut(1, 50, 3, 3)},
		{command: "seq", output: strings.Repeat("ok\n", 40), delivered: "ok\n[ktx: 39 lines omitted]\n", profile: "short"},
	}
	// More profiles and tools than either list shows.
	for i := range statsRefetchGroupLimit + 5 {
		steps = append(steps, refetchStep{tool: fmt.Sprintf("tool%03d", i), command: "x", output: refetchLines(i, i+30), delivered: refetchCut(i, i+30, 1+i%5, 2), profile: fmt.Sprintf("profile%03d", i)})
	}
	seedRefetchSteps(t, db, steps)
	// Later recompression of an already delivered call changes nothing.
	if err := db.InsertCompressed(&dbpkg.Compressed{ID: "laterartifactttt", SourceID: "call000000000000", Output: "x", ContentHash: dbpkg.ContentHash("x"), Pipeline: "[]", Timestamp: refetchStart.Add(time.Minute).Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}

	report := runRefetchReport(t, db)
	var out bytes.Buffer
	if _, err := statsBreakdownLogic(nil, FormatJSON, time.Hour, refetchStart.Add(30*time.Minute), db, &out); err != nil {
		t.Fatal(err)
	}
	var breakdown statsBreakdown
	if err := json.Unmarshal(out.Bytes(), &breakdown); err != nil {
		t.Fatal(err)
	}
	if want := breakdown.Tokens.RawEstimated - breakdown.Tokens.DeliveredEstimated; report.Totals.GrossSavedEstimated != want || want == 0 {
		t.Errorf("gross saved = %d, breakdown raw minus delivered = %d", report.Totals.GrossSavedEstimated, want)
	}
	if report.Calls != breakdown.Calls {
		t.Errorf("calls = %+v, breakdown = %+v", report.Calls, breakdown.Calls)
	}
	if report.Window != breakdown.Window {
		t.Errorf("window = %+v, breakdown = %+v", report.Window, breakdown.Window)
	}

	profiles, commands := []statsRefetchTotals{report.ByProfile.Other}, []statsRefetchTotals{report.ByCommand.Other}
	for _, group := range report.ByProfile.Groups {
		profiles = append(profiles, group.statsRefetchTotals)
	}
	for _, group := range report.ByCommand.Groups {
		commands = append(commands, group.statsRefetchTotals)
	}
	for name, groups := range map[string][]statsRefetchTotals{"profile": profiles, "command": commands} {
		if len(groups) != statsRefetchGroupLimit+1 || groups[0].CompressedCalls == 0 {
			t.Fatalf("%s groups = %d with %d other calls, want a full list and an other row", name, len(groups)-1, groups[0].CompressedCalls)
		}
		if got, want := sumRefetchTotals(groups), sumRefetchTotals([]statsRefetchTotals{report.Totals}); got != want {
			t.Errorf("%s groups add up to\n%+v\nwant\n%+v", name, got, want)
		}
	}
	totals := report.Totals
	if totals.Checked.GrossSavedEstimated+totals.NotChecked.GrossSavedEstimated != totals.GrossSavedEstimated ||
		totals.Checked.Calls+totals.NotChecked.Calls != totals.CompressedCalls {
		t.Errorf("checked and not checked do not add up: %+v", totals)
	}
}

type refetchSums struct {
	calls, gross, checked, checkedGross, refetched, net                int
	omitted, returned, kept, repeated, complete, incomplete, exp, seen int
	notChecked                                                         statsRefetchNotChecked
}

func sumRefetchTotals(groups []statsRefetchTotals) refetchSums {
	var sum refetchSums
	for _, g := range groups {
		sum.calls += g.CompressedCalls
		sum.gross += g.GrossSavedEstimated
		sum.checked += g.Checked.Calls
		sum.checkedGross += g.Checked.GrossSavedEstimated
		if g.Checked.RefetchedEstimated != nil {
			sum.refetched += *g.Checked.RefetchedEstimated
			sum.net += *g.Checked.NetEstimated
		}
		sum.omitted += g.Checked.OmittedLines.Total
		sum.returned += g.Checked.OmittedLines.Returned
		sum.kept += g.Checked.BaselineLines.Total
		sum.repeated += g.Checked.BaselineLines.Returned
		sum.complete += g.Checked.Lookahead.CompleteCalls
		sum.incomplete += g.Checked.Lookahead.IncompleteCalls
		sum.exp += g.Checked.Lookahead.ExpectedOutputs
		sum.seen += g.Checked.Lookahead.SearchedOutputs
		sum.notChecked.merge(g.NotChecked.statsRefetchSavings)
		sum.notChecked.NoLaterOutput.merge(g.NotChecked.NoLaterOutput)
		sum.notChecked.Rewritten.merge(g.NotChecked.Rewritten)
		sum.notChecked.ShortLinesOnly.merge(g.NotChecked.ShortLinesOnly)
	}
	return sum
}

func TestStatsRefetchOutputContract(t *testing.T) {
	db := openMemoryDB(t)
	seedRefetchSteps(t, db, []refetchStep{
		{command: "git diff --secret-flag", output: refetchLines(1, 40), delivered: refetchCut(1, 40, 5, 5), profile: "tight"},
		{command: "private-tool --secret-flag", output: refetchLines(1, 60), delivered: refetchCut(1, 60, 5, 5)},
		{command: "sed --secret-flag", output: refetchLines(6, 14)},
	})
	now := refetchStart.Add(30 * time.Minute)

	var jsonOut, textOut bytes.Buffer
	if _, err := statsRefetchLogic(nil, FormatJSON, time.Hour, now, db, &jsonOut); err != nil {
		t.Fatal(err)
	}
	if _, err := statsRefetchLogic(nil, FormatText, time.Hour, now, db, &textOut); err != nil {
		t.Fatal(err)
	}
	for name, output := range map[string]string{"json": jsonOut.String(), "text": textOut.String()} {
		for _, private := range []string{"secret-flag", "private-tool", "generated line"} {
			if strings.Contains(output, private) {
				t.Errorf("%s output contains %q from a call", name, private)
			}
		}
		for _, limit := range statsRefetchLimits {
			if !strings.Contains(output, limit) {
				t.Errorf("%s output is missing the limit %q", name, limit)
			}
		}
	}

	var raw map[string]any
	if err := json.Unmarshal(jsonOut.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	object := func(parent map[string]any, key string) map[string]any { return parent[key].(map[string]any) }
	first := func(list map[string]any) map[string]any { return list["groups"].([]any)[0].(map[string]any) }
	assertStatsJSONKeys(t, raw, "schema_version", "generated_at", "window", "method", "limits", "calls", "totals", "by_profile", "by_command")
	if raw["schema_version"] != float64(statsRefetchSchemaVersion) {
		t.Errorf("schema_version = %v", raw["schema_version"])
	}
	assertStatsJSONKeys(t, object(raw, "method"), "lookahead_outputs", "minimum_line_characters")
	assertStatsJSONKeys(t, object(raw, "calls"), "total_with_output", "with_compressed_artifact", "replaced_by_runtime")
	totals := object(raw, "totals")
	assertStatsJSONKeys(t, totals, "compressed_calls", "gross_saved_estimated", "checked", "not_checked")
	checked := object(totals, "checked")
	assertStatsJSONKeys(t, checked, "calls", "gross_saved_estimated", "refetched_estimated", "net_estimated", "net_after_baseline_estimated", "omitted_lines", "baseline_lines", "lookahead")
	assertStatsJSONKeys(t, object(checked, "omitted_lines"), "total", "returned", "returned_pct")
	assertStatsJSONKeys(t, object(checked, "baseline_lines"), "total", "returned", "returned_pct")
	assertStatsJSONKeys(t, object(checked, "lookahead"), "complete_calls", "incomplete_calls", "expected_outputs", "searched_outputs", "coverage_pct")
	assertStatsJSONKeys(t, object(totals, "not_checked"), "calls", "gross_saved_estimated", "no_later_output", "rewritten", "short_lines_only")
	for _, list := range []string{"by_profile", "by_command"} {
		assertStatsJSONKeys(t, object(raw, list), "group_limit", "distinct_groups", "omitted_distinct_groups", "groups", "other")
	}
	assertStatsJSONKeys(t, first(object(raw, "by_profile")), "profile", "compressed_calls", "gross_saved_estimated", "checked", "not_checked")
	assertStatsJSONKeys(t, first(object(raw, "by_command")), "tool", "command", "subcommand", "compressed_calls", "gross_saved_estimated", "checked", "not_checked")
	if group := first(object(raw, "by_profile")); group["profile"] != nil {
		t.Errorf("profile of a call without disposition evidence = %v, want null", group["profile"])
	}
	if group := first(object(raw, "by_command")); group["command"] != nil {
		t.Errorf("unlisted command label = %v, want null", group["command"])
	}

	columns := statsTextColumns(t, textOut.String())
	for column, want := range map[string]string{"COMPRESSED": "2", "CHECKED": "2", "REFETCHED": "63", "LOOKAHEAD_PCT": "10.00", "NOT_CHECKED": "0"} {
		if columns[column] != want {
			t.Errorf("text column %s = %q, want %q\n%s", column, columns[column], want, textOut.String())
		}
	}
	if !strings.Contains(textOut.String(), "bash  git      diff") {
		t.Errorf("text output has no git diff row:\n%s", textOut.String())
	}
}

func TestStatsRefetchDispatch(t *testing.T) {
	t.Setenv("KTX_DB", t.TempDir()+"/ktx.db")
	for _, test := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"stats", "refetch", "--window", "24h"}, ExitOK, `"schema_version":1`},
		{[]string{"stats", "refetch", "--window", "24h", "--format", "text"}, ExitOK, "NET_AFTER_BASELINE"},
		{[]string{"stats", "refetch", "--help"}, ExitOK, "Usage: ktx stats refetch"},
		{[]string{"stats", "refetch", "--limit", "5"}, ExitUsage, "--limit is only valid for grouped stats"},
		{[]string{"stats", "refetch", "extra"}, ExitUsage, "unexpected argument"},
	} {
		var stdout, stderr bytes.Buffer
		if code := runWith(test.args, &stdout, &stderr); code != test.code || !strings.Contains(stdout.String()+stderr.String(), test.want) {
			t.Errorf("%v exit=%d, want %d with %q\nstdout=%s\nstderr=%s", test.args, code, test.code, test.want, stdout.String(), stderr.String())
		}
	}
}

// A report that cannot finish prints an error instead of partial figures.
func TestReportsPrintNothingWhenAReadFails(t *testing.T) {
	window := 30 * time.Minute
	now := refetchStart.Add(window)
	for name, report := range map[string]func(*dbpkg.DB, string, *bytes.Buffer) error{
		"stats": func(db *dbpkg.DB, format string, out *bytes.Buffer) error {
			_, err := statsLogic(nil, format, statsDefaultLimit, db, out)
			return err
		},
		"summary": func(db *dbpkg.DB, format string, out *bytes.Buffer) error {
			_, err := statsSummaryLogic(nil, format, window, now, db, out)
			return err
		},
		"breakdown": func(db *dbpkg.DB, format string, out *bytes.Buffer) error {
			_, err := statsBreakdownLogic(nil, format, window, now, db, out)
			return err
		},
		"refetch": func(db *dbpkg.DB, format string, out *bytes.Buffer) error {
			_, err := statsRefetchLogic(nil, format, window, now, db, out)
			return err
		},
		"list": func(db *dbpkg.DB, format string, out *bytes.Buffer) error {
			_, err := listLogic(nil, format, db, out)
			return err
		},
	} {
		for _, format := range []string{FormatJSON, FormatText} {
			db := openMemoryDB(t)
			seedRefetchSteps(t, db, []refetchStep{{command: "ls", output: refetchLines(1, 40)}, {command: "ls", output: refetchLines(1, 40)}})
			// The calls can be listed, but not their artifacts.
			if _, err := db.DB().Exec(`PRAGMA foreign_keys = OFF; DROP TABLE compressed; ALTER TABLE tool_calls RENAME COLUMN cost TO former_cost`); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := report(db, format, &out); err == nil || out.Len() != 0 {
				t.Errorf("%s %s: error = %v, output = %q; want an error and no output", name, format, err, out.String())
			}
		}
	}
}
