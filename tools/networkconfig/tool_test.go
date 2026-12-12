package networkconfig

import (
	"strings"
	"testing"

	"github.com/cn-maul/OpenTools/sdk/tool"
)

// TestDecodeJSONSkipsBOM covers the result file Windows PowerShell 5.1 writes
// with -Encoding UTF8: it carries a byte order mark that encoding/json rejects.
func TestDecodeJSONSkipsBOM(t *testing.T) {
	payload := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"ok":true,"error":""}`)...)
	var result elevatedResult
	if err := decodeJSON(payload, &result); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if !result.OK {
		t.Fatal("ok was not decoded")
	}
	if err := decodeJSON([]byte("\n  {\"ok\":false,\"error\":\"x\"}  \n"), &result); err != nil {
		t.Fatalf("decode with padding failed: %v", err)
	}
	if result.Error != "x" {
		t.Fatalf("error = %q, want x", result.Error)
	}
}

func sampleResults() []probeResult {
	return []probeResult{
		{Provider: provider{Key: "a", Name: "甲 DNS", Servers: []string{"1.1.1.1"}}, Attempts: 6, Successes: 6, MedianMS: 12.5, JitterMS: 2},
		{Provider: provider{Key: "b", Name: "乙 DNS", Servers: []string{"2.2.2.2"}}, Attempts: 6, Successes: 3, MedianMS: 180, JitterMS: 30},
		{Provider: provider{Key: "c", Name: "丙 DNS", Servers: []string{"3.3.3.3"}}, Attempts: 6, Successes: 0},
	}
}

// TestBenchmarkSectionsAreValid keeps the streamed sections inside the result
// contract, including the empty layout published before the first probe ends.
func TestBenchmarkSectionsAreValid(t *testing.T) {
	item := adapter{Name: "WLAN", DNS: []string{"9.9.9.9"}}
	cases := []struct {
		name    string
		results []probeResult
		ready   bool
	}{
		{name: "empty", results: nil, ready: false},
		{name: "partial", results: sampleResults()[:1], ready: false},
		{name: "ready", results: sampleResults(), ready: true},
	}
	for _, testCase := range cases {
		for _, section := range benchmarkSections(testCase.results, item, testCase.ready) {
			if err := tool.ValidateSection(section); err != nil {
				t.Fatalf("%s: section %q is invalid: %v", testCase.name, section.ID, err)
			}
		}
	}
}

// TestBenchmarkNoteWarnsOnlyWhenCurrentIsNotFastest keeps the hint honest.
func TestBenchmarkNoteWarnsOnlyWhenCurrentIsNotFastest(t *testing.T) {
	results := sampleResults()
	item := adapter{Name: "WLAN", DNS: []string{"9.9.9.9"}}
	if note := benchmarkNote(results, item, true); !strings.Contains(note, "不是本次最快") {
		t.Fatalf("note = %q, want a warning", note)
	}
	item.DNS = []string{"1.1.1.1"}
	if note := benchmarkNote(results, item, true); note != "" {
		t.Fatalf("note = %q, want none when the fastest is already in use", note)
	}
	if note := benchmarkNote(results, item, false); note != "" {
		t.Fatalf("note = %q, want none while the benchmark runs", note)
	}
}
