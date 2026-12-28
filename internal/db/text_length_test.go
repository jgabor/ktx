package db

import (
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTextLengthMatchesSQLiteForTextWithoutNUL(t *testing.T) {
	d := openMemoryDB(t)
	texts := []string{"", "plain", "héllo 界 🙂", "\x80", "\xc3", "\xc3\xa9\xa9\xa9", "\xff\xfe\x80\x80z", "a\xe7\x95", "\xbf\xc0\xc1"}
	random := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		// Mostly bytes that start or continue a character, so invalid
		// sequences are common.
		text := make([]byte, random.IntN(12))
		for i := range text {
			text[i] = []byte{'a', 0x7f, 0x80, 0xbf, 0xc0, 0xc3, 0xe7, 0xf0, 0xff, byte(1 + random.IntN(255))}[random.IntN(10)]
		}
		texts = append(texts, string(text))
	}
	for _, text := range texts {
		var got, want int64
		if err := d.db.QueryRow(`SELECT ktx_text_length(?1), LENGTH(?1)`, text).Scan(&got, &want); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("length of %q = %d, SQLite LENGTH = %d", text, got, want)
		}
	}
	var null, blob any
	if err := d.db.QueryRow(`SELECT ktx_text_length(NULL), ktx_text_length(x'00C3A900')`).Scan(&null, &blob); err != nil || null != nil || blob != int64(4) {
		t.Errorf("NULL and BLOB lengths = %v, %v, %v; want nil and 4", null, blob, err)
	}
}

func TestStatsCountTextAfterNUL(t *testing.T) {
	d := openMemoryDB(t)
	from := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	at := from.Format(time.RFC3339Nano)
	output := "ab\x00" + strings.Repeat("é", 100) + "\x00"
	seedSessionAndCalls(t, d, []callFixture{
		{id: "nulcallnulcallaa", tool: "bash", output: output, timestamp: at},
		{id: "nulcallnulcallbb", tool: "bash", output: output, timestamp: at},
	})
	seedCompressedWithID(t, d, "nulartifactnulaa", "nulcallnulcallaa", "\x00héé", at)

	call, err := d.GetToolCall("nulcallnulcallaa")
	if err != nil || call.Output != output {
		t.Fatalf("stored output = %q, %v; want every byte back", call.Output, err)
	}
	rows, err := d.StatsSummaryRows(from, from)
	if err != nil {
		t.Fatal(err)
	}
	if got := [][2]int{{rows[0].RawChars, rows[0].DeliveredChars}, {rows[1].RawChars, rows[1].DeliveredChars}}; !reflect.DeepEqual(got, [][2]int{{104, 4}, {104, 104}}) {
		t.Errorf("summary characters = %v, want [[104 4] [104 104]]", got)
	}
	ranked, err := d.StatsRows()
	if err != nil {
		t.Fatal(err)
	}
	if len(ranked) != 2 || ranked[0].RawBytes != 104 || ranked[0].DeliveredBytes != 4 {
		t.Errorf("ranking rows = %+v", ranked)
	}
	calls, err := d.RefetchCalls(from, from)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.RefetchTexts(calls[:1], func(_ RefetchCall, text RefetchText) {
		if text.RawChars != 104 || text.DeliveredChars != 4 || text.Original != output || text.Delivered != "\x00héé" {
			t.Errorf("refetch text = %+v", text)
		}
	}); err != nil {
		t.Fatal(err)
	}
}
