// Package refetch estimates how much of the text ktx cut from tool output an
// agent received again in later outputs of the same session.
//
// Matching works on whole lines. A line is compared after ANSI codes,
// surrounding whitespace, and one leading line number are removed, so
// `sed -n 40,80p file`, `cat -n file`, and `grep -n` output all match the lines
// they repeat. Short lines are ignored because they repeat by chance.
package refetch

import (
	"encoding/json"
	"hash/maphash"
	"strings"
	"unicode/utf8"

	"github.com/jgabor/ktx/internal/pipeline/stages"
)

const (
	// Lookahead is how many later outputs of a session are searched for the
	// lines cut from one call.
	Lookahead = 15
	// MinLineCharacters is the shortest line that takes part in matching.
	MinLineCharacters = 20
)

// Change says how a delivered output differs from its original.
type Change int

const (
	// LinesCut means whole lines are missing and at least one is long enough
	// to be recognized later.
	LinesCut Change = iota
	// ShortLinesCut means lines are missing, but none can be recognized later.
	ShortLinesCut
	// FormattingOnly means no line with text is missing: only ANSI codes,
	// blank lines, or surrounding whitespace went away.
	FormattingOnly
	// Rewritten means the delivered text is not a selection of the original
	// lines, for example after a replacement or JSON compaction. Which lines
	// the agent missed is unknown.
	Rewritten
)

// Trim follows the lines of one shortened output through later outputs.
type Trim struct {
	Change Change

	// OmittedLines were cut; KeptLines were delivered. A line whose text was
	// both cut and delivered counts as neither.
	OmittedLines int
	KeptLines    int
	// Returned lines appeared again in a later output. Each later line counts
	// for one Trim at most, the most recent one that is still missing it.
	OmittedReturned int
	KeptReturned    int
	// RefetchedCharacters is the size of the later lines behind
	// OmittedReturned, including line numbers and newlines.
	RefetchedCharacters int
	// LaterOutputs is how many later outputs with known content were searched.
	LaterOutputs int

	seen    int // later outputs so far, known or not
	omitted map[uint64]int
	kept    map[uint64]int
}

// Compare finds the lines that delivered leaves out of original.
func Compare(original, delivered string) *Trim {
	source := textLines(original)
	sent := textLines(delivered)
	if !selects(source, sent) {
		return &Trim{Change: Rewritten}
	}

	sourceCounts := lineCounts(source)
	sentCounts := lineCounts(sent)
	trim := &Trim{omitted: map[uint64]int{}, kept: map[uint64]int{}}
	for key, count := range sourceCounts {
		switch sentCounts[key] {
		case 0:
			trim.omitted[key] = count
			trim.OmittedLines += count
		case count:
			trim.kept[key] = count
			trim.KeptLines += count
		}
	}
	if trim.OmittedLines > 0 {
		return trim
	}
	trim.Change = FormattingOnly
	sentLines := 0
	for _, line := range sent {
		if !isMarker(line) {
			sentLines++
		}
	}
	if sentLines < len(source) {
		trim.Change = ShortLinesCut
	}
	return trim
}

// Session matches the recorded outputs of one session, fed in order.
type Session struct {
	open []*Trim // oldest first
}

// Watching reports whether the next output will be searched.
func (s *Session) Watching() bool { return len(s.open) > 0 }

// Observe searches the session's next output, as the agent received it, for
// lines missing from earlier calls.
func (s *Session) Observe(delivered string) {
	if !s.Watching() {
		return
	}
	forEachLine(plainText(recordOutput(delivered)), func(line string) {
		key, ok := lineKey(strings.TrimSpace(line))
		if !ok {
			return
		}
		// One later line satisfies every call still missing it, but only the
		// most recent call is charged.
		var omitted, kept bool
		for i := len(s.open) - 1; i >= 0; i-- {
			trim := s.open[i]
			if take(trim.omitted, key) && !omitted {
				omitted = true
				trim.OmittedReturned++
				trim.RefetchedCharacters += utf8.RuneCountInString(line) + 1
			}
			if take(trim.kept, key) && !kept {
				kept = true
				trim.KeptReturned++
			}
		}
	})
	for _, trim := range s.open {
		trim.LaterOutputs++
	}
	s.advance()
}

// Skip passes over the session's next output because its content is unknown.
// It still uses up one place in the lookahead.
func (s *Session) Skip() { s.advance() }

// Add starts following trim through the outputs that come after it.
func (s *Session) Add(trim *Trim) {
	if trim.Change == LinesCut {
		s.open = append(s.open, trim)
	}
}

func (s *Session) advance() {
	open := s.open[:0]
	for _, trim := range s.open {
		trim.seen++
		if trim.seen < Lookahead {
			open = append(open, trim)
			continue
		}
		trim.omitted, trim.kept = nil, nil
	}
	clear(s.open[len(open):])
	s.open = open
}

func take(lines map[uint64]int, key uint64) bool {
	count, ok := lines[key]
	if !ok {
		return false
	}
	if count == 1 {
		delete(lines, key)
	} else {
		lines[key] = count - 1
	}
	return true
}

// selects reports whether sent is source with lines left out, ignoring ktx
// markers and a last line that a size limit cut short.
func selects(source, sent []string) bool {
	next := 0
	for i, line := range sent {
		found := next
		for found < len(source) && source[found] != line {
			found++
		}
		if found < len(source) {
			next = found + 1
			continue
		}
		if isMarker(line) {
			continue
		}
		if i+1 == len(sent) || !strings.HasPrefix(sent[i+1], "[ktx: truncated ") {
			return false
		}
		for next < len(source) && !strings.HasPrefix(source[next], line) {
			next++
		}
		if next == len(source) {
			return false
		}
		next++
	}
	return true
}

func isMarker(line string) bool { return strings.HasPrefix(line, "[ktx: ") }

func lineCounts(lines []string) map[uint64]int {
	counts := make(map[uint64]int, len(lines))
	for _, line := range lines {
		if key, ok := lineKey(line); ok {
			counts[key]++
		}
	}
	return counts
}

// textLines returns the lines that hold text, without surrounding whitespace.
func textLines(output string) []string {
	var lines []string
	forEachLine(plainText(output), func(line string) {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	})
	return lines
}

// forEachLine splits on both LF and CR, as the normalize stage does.
func forEachLine(text string, visit func(string)) {
	for text != "" {
		end := strings.IndexAny(text, "\r\n")
		if end < 0 {
			visit(text)
			return
		}
		visit(text[:end])
		text = text[end+1:]
	}
}

func plainText(output string) string {
	if !strings.Contains(output, "\x1b") {
		return output
	}
	plain, err := stages.StripANSI([]byte(output))
	if err != nil {
		return output
	}
	return string(plain)
}

// recordOutput returns the output held by a printed ktx tool-call record, whose
// line breaks are escaped inside one JSON line. Other text returns unchanged.
func recordOutput(delivered string) string {
	if !strings.HasPrefix(delivered, `{"id":"`) || !strings.Contains(delivered, `"content_hash"`) {
		return delivered
	}
	var record struct {
		SessionID string  `json:"session_id"`
		Output    *string `json:"output"`
	}
	if json.Unmarshal([]byte(delivered), &record) != nil || record.SessionID == "" || record.Output == nil {
		return delivered
	}
	return *record.Output
}

var hashSeed = maphash.MakeSeed()

// lineKey identifies a trimmed line for matching. Lines are kept as hashes so
// that following a call does not hold its output in memory.
func lineKey(line string) (uint64, bool) {
	line = trimLineNumber(line)
	if utf8.RuneCountInString(line) < MinLineCharacters {
		return 0, false
	}
	return maphash.String(hashSeed, line), true
}

// trimLineNumber removes one leading line number and its separator, as printed
// by cat -n, grep -n, and similar commands.
func trimLineNumber(line string) string {
	digits := 0
	for digits < len(line) && line[digits] >= '0' && line[digits] <= '9' {
		digits++
	}
	if digits == 0 {
		return line
	}
	for _, separator := range []string{"\t", ":", "|", "→", "-"} {
		if rest, ok := strings.CutPrefix(line[digits:], separator); ok {
			return strings.TrimSpace(rest)
		}
	}
	return line
}
