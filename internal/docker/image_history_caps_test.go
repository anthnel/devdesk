package docker

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// OC-41 (DEVDESK-852), safety bounds of ParseImageHistory: an instruction is cut at 16 KiB on a
// UTF-8 boundary and ends with an ellipsis, and at most 1000 layers are read. What goes is the
// end, so nothing the view masks is exposed by the cut.

func TestParseImageHistoryCutsALongInstruction(t *testing.T) {
	for name, unit := range map[string]string{"ascii": "a", "multi-byte": "é", "four bytes": "😀"} {
		t.Run(name, func(t *testing.T) {
			command := "RUN " + strings.Repeat(unit, 20_000)
			got := ParseImageHistory([]byte(historyID12 + "\t2024-06-12T21:11:51Z\t7\t" + command + "\n"))

			if len(got) != 1 {
				t.Fatalf("%d layers, want 1", len(got))
			}
			by := got[0].CreatedBy
			if !utf8.ValidString(by) {
				t.Errorf("the cut left invalid UTF-8")
			}
			if !strings.HasSuffix(by, "…") {
				t.Errorf("a cut instruction does not end with an ellipsis: %q", by[len(by)-10:])
			}
			if len(by) > 16*1024+len("…") {
				t.Errorf("CreatedBy is %d bytes, want at most 16 KiB and the marker", len(by))
			}
			if !strings.HasPrefix(by, "RUN "+unit) {
				t.Error("the cut removed the beginning, not the end")
			}
			if got[0].Size != 7 || !got[0].SizeKnown {
				t.Errorf("the cut touched the other fields: %+v", got[0])
			}
		})
	}
}

func TestParseImageHistoryLeavesAnInstructionAtTheLimitAlone(t *testing.T) {
	command := strings.Repeat("a", 16*1024)
	got := ParseImageHistory([]byte(historyID12 + "\t2024-06-12T21:11:51Z\t7\t" + command + "\n"))

	if len(got) != 1 || got[0].CreatedBy != command {
		t.Errorf("an instruction of exactly 16 KiB was changed: %d layers", len(got))
	}
}

func TestParseImageHistoryReadsAtMostAThousandLayers(t *testing.T) {
	var b strings.Builder
	for i := range 1500 {
		fmt.Fprintf(&b, "%s\t2024-06-12T21:11:51Z\t%d\tRUN step %d\n", historyID12, i, i)
	}

	got := ParseImageHistory([]byte(b.String()))

	if len(got) != 1000 {
		t.Fatalf("%d layers, want the first 1000", len(got))
	}
	if got[0].CreatedBy != "RUN step 0" || got[999].CreatedBy != "RUN step 999" {
		t.Errorf("the layers kept are not the first thousand: %q ... %q", got[0].CreatedBy, got[999].CreatedBy)
	}
}
