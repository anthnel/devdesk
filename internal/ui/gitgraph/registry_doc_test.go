package gitgraph

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/components"
)

// The table of the registry in docs/architecture/git-graph.md ("The registry") is the registry's:
// every reason of the registry has a row with its code and its level, the fixed words of its
// sentence are in the row, and no row names a code the registry does not hold. The cell reasons
// (the sentences of the key table) are one row, as the document says.
func TestTheDocumentListsEveryReasonOfTheRegistry(t *testing.T) {
	doc, err := os.ReadFile(gitDocPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(doc)
	start := strings.Index(text, "\n### The registry\n")
	if start < 0 {
		t.Fatal(`docs/architecture/git-graph.md has no "The registry" section`)
	}
	section := text[start+1:]
	if end := strings.Index(section[4:], "\n### "); end >= 0 {
		section = section[:end+4]
	}
	// a row names one code, or several that share a level and a cell: "`a`, `b`"
	rowPattern := regexp.MustCompile("(?m)^\\| ((?:`[a-z-]+`(?:, )?)+) \\| (Warn|Error|Info) \\| (.+) \\|$")
	codePattern := regexp.MustCompile("`([a-z-]+)`")
	rows := map[Code][2]string{}
	for _, m := range rowPattern.FindAllStringSubmatch(section, -1) {
		for _, c := range codePattern.FindAllStringSubmatch(m[1], -1) {
			if _, dup := rows[Code(c[1])]; dup {
				t.Errorf("the document lists %q twice", c[1])
			}
			rows[Code(c[1])] = [2]string{m[2], m[3]}
		}
	}
	levels := map[string]components.Level{"Warn": components.LevelWarning, "Error": components.LevelError, "Info": components.LevelInfo}
	for _, e := range Entries() {
		if e.Scope == ScopeCell {
			continue
		}
		row, ok := rows[e.Code]
		if !ok {
			t.Errorf("the document has no row for the reason %q", e.Code)
			continue
		}
		delete(rows, e.Code)
		if levels[row[0]] != e.Level {
			t.Errorf("%s: the document says %s", e.Code, row[0])
		}
		for _, word := range strings.Split(e.Format, "%s") {
			if word = strings.TrimSpace(word); word != "" && !strings.Contains(row[1], word) {
				t.Errorf("%s: the row does not hold the words %q of the sentence %q", e.Code, word, e.Format)
			}
		}
	}
	for code := range rows {
		t.Errorf("the document lists %q, which the registry does not hold", code)
	}
}
