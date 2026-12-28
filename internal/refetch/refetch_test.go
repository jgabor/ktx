package refetch

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jgabor/ktx/internal/pipeline"
	"github.com/jgabor/ktx/internal/pipeline/stages"
)

func numberedLines(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "generated line of text %04d\n", i)
	}
	return b.String()
}

func applyStages(t *testing.T, input string, names ...string) string {
	t.Helper()
	registry := pipeline.NewRegistry()
	stages.RegisterBuiltins(registry)
	for _, name := range names {
		stage, known, err := registry.Lookup(name)
		if err != nil || !known {
			t.Fatalf("stage %q: %v", name, err)
		}
		out, err := stage.Apply([]byte(input))
		if err != nil {
			t.Fatalf("stage %q: %v", name, err)
		}
		input = string(out)
	}
	return input
}

func TestCompareClassifiesStageOutput(t *testing.T) {
	long := numberedLines(1, 40)
	messy := "\x1b[31m" + strings.ReplaceAll(long, "\n", "  \r\n\n\n")
	for _, test := range []struct {
		name                  string
		original              string
		stages                []string
		want                  Change
		wantOmitted, wantKept int
	}{
		{name: "keep ends", original: long, stages: []string{"keep-ends:5:5"}, want: LinesCut, wantOmitted: 30, wantKept: 10},
		{name: "head", original: long, stages: []string{"head:10"}, want: LinesCut, wantOmitted: 30, wantKept: 10},
		{name: "grep", original: long, stages: []string{"grep-v:000"}, want: LinesCut, wantOmitted: 9, wantKept: 31},
		{name: "sanitize then keep ends", original: messy, stages: []string{"strip-ansi", "dedup-blank", "normalize", "keep-ends:20:20"}, want: LinesCut, wantOmitted: 20, wantKept: 20},
		{name: "truncate inside a line", original: long, stages: []string{"truncate:290"}, want: LinesCut, wantOmitted: 30, wantKept: 10},
		{name: "token budget", original: long, stages: []string{"token-budget:71"}, want: LinesCut, wantOmitted: 30, wantKept: 10},
		{name: "formatting only", original: messy, stages: []string{"strip-ansi", "dedup-blank", "normalize"}, want: FormattingOnly, wantKept: 40},
		{name: "short lines only", original: strings.Repeat("ok\nfine\n", 40), stages: []string{"keep-ends:2:2"}, want: ShortLinesCut},
		{name: "replacement", original: long, stages: []string{"replace:generated::made", "keep-ends:5:5"}, want: Rewritten},
		{name: "json compaction", original: "{\n  \"first\": \"a longer json value\",\n  \"second\": 2\n}\n", stages: []string{"json-compact"}, want: Rewritten},
	} {
		t.Run(test.name, func(t *testing.T) {
			delivered := applyStages(t, test.original, test.stages...)
			if delivered == test.original {
				t.Fatal("stages changed nothing")
			}
			trim := Compare(test.original, delivered)
			if trim.Change != test.want || trim.OmittedLines != test.wantOmitted || trim.KeptLines != test.wantKept {
				t.Errorf("change=%d omitted=%d kept=%d, want %d, %d, %d\ndelivered:\n%s",
					trim.Change, trim.OmittedLines, trim.KeptLines, test.want, test.wantOmitted, test.wantKept, delivered)
			}
		})
	}
}

func TestCompareIgnoresTextBothCutAndDelivered(t *testing.T) {
	rule := strings.Repeat("-", 30) + "\n"
	original := rule + numberedLines(1, 3) + rule + numberedLines(4, 6)
	trim := Compare(original, rule+numberedLines(1, 1)+"[ktx: 4 lines omitted]\n"+numberedLines(5, 6))
	if trim.OmittedLines != 3 || trim.KeptLines != 3 {
		t.Errorf("omitted=%d kept=%d, want 3 and 3 without the repeated rule", trim.OmittedLines, trim.KeptLines)
	}
}

func TestSessionMatchesNumberedLinesAndRecords(t *testing.T) {
	original := numberedLines(1, 40)
	delivered := applyStages(t, original, "keep-ends:5:5")
	var numbered strings.Builder
	for i, line := range strings.Split(strings.TrimSpace(numberedLines(6, 35)), "\n") {
		fmt.Fprintf(&numbered, "%6d\t%s\n", i+6, line)
	}
	record, err := json.Marshal(struct {
		ID          string `json:"id"`
		SessionID   string `json:"session_id"`
		Output      string `json:"output"`
		ContentHash string `json:"content_hash"`
	}{"aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb", original, "hash"})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, later   string
		omitted, kept int
	}{
		{"plain", numberedLines(6, 35), 30, 0},
		{"cat -n", numbered.String(), 30, 0},
		{"grep -n", strings.ReplaceAll(numbered.String(), "\t", ":"), 30, 0},
		{"colored", "\x1b[32m" + strings.ReplaceAll(numberedLines(6, 35), "\n", "\x1b[0m\n\x1b[32m"), 30, 0},
		{"printed record", string(record) + "\n", 30, 10},
		{"unrelated", numberedLines(100, 200), 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var session Session
			trim := Compare(original, delivered)
			session.Add(trim)
			session.Observe(test.later)
			if trim.OmittedReturned != test.omitted || trim.KeptReturned != test.kept {
				t.Errorf("returned omitted=%d kept=%d, want %d and %d", trim.OmittedReturned, trim.KeptReturned, test.omitted, test.kept)
			}
			if (trim.RefetchedCharacters > 0) != (test.omitted > 0) {
				t.Errorf("refetched characters = %d", trim.RefetchedCharacters)
			}
		})
	}
}

func TestSessionCountsEachReturnOnce(t *testing.T) {
	original := numberedLines(1, 40)
	delivered := applyStages(t, original, "keep-ends:5:5")
	first, second := Compare(original, delivered), Compare(original, delivered)
	var session Session
	session.Add(first)
	session.Observe(delivered)
	session.Add(second)
	session.Observe(numberedLines(6, 35))
	session.Observe(numberedLines(6, 35))

	if second.OmittedReturned != 30 {
		t.Errorf("latest trim returned = %d, want 30", second.OmittedReturned)
	}
	if first.OmittedReturned != 0 {
		t.Errorf("earlier trim returned = %d, want 0: the fetch counts once", first.OmittedReturned)
	}
	if want := len(numberedLines(6, 35)); second.RefetchedCharacters != want {
		t.Errorf("refetched characters = %d, want %d: a repeat of returned lines is not a second fetch", second.RefetchedCharacters, want)
	}
}

func TestSessionLookahead(t *testing.T) {
	original := numberedLines(1, 40)
	delivered := applyStages(t, original, "keep-ends:5:5")
	for _, test := range []struct {
		name                       string
		before, unknown            int
		wantReturned, wantSearched int
	}{
		{name: "last output in reach", before: Lookahead - 1, wantReturned: 30, wantSearched: Lookahead},
		{name: "first output out of reach", before: Lookahead, wantSearched: Lookahead},
		{name: "unknown output uses a place", before: Lookahead - 2, unknown: 1, wantReturned: 30, wantSearched: Lookahead - 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			var session Session
			trim := Compare(original, delivered)
			session.Add(trim)
			for range test.unknown {
				session.Skip()
			}
			for range test.before {
				session.Observe("nothing to see")
			}
			session.Observe(numberedLines(6, 35))
			if trim.OmittedReturned != test.wantReturned || trim.LaterOutputs != test.wantSearched {
				t.Errorf("returned=%d searched=%d, want %d and %d", trim.OmittedReturned, trim.LaterOutputs, test.wantReturned, test.wantSearched)
			}
		})
	}
}
