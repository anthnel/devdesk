package gitread

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func h(c byte) string { return strings.Repeat(string(c), 40) }

// record is one commit as the log format prints it: five fields, the last ending the record
// with the NUL of -z.
func record(hash, parents, author, at, subject string) string {
	return strings.Join([]string{hash, parents, author, at, subject}, "\x00") + "\x00"
}

func TestParseLogReadsACommit(t *testing.T) {
	out := record(h('a'), h('b')+" "+h('c'), "Ada  ", "1700000000", "the subject  ") +
		record(h('b'), "", "Bob", "0", "root")
	got, err := parseLog(out, false)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %d commits, err %v", len(got), err)
	}
	c := got[0]
	if c.Hash != h('a') || len(c.Parents) != 2 || c.Parents[0] != h('b') || c.Parents[1] != h('c') {
		t.Errorf("hash and parents: %+v", c)
	}
	// git pads each field to its width: the padding is not part of the value
	if c.Author != "Ada" || c.Subject != "the subject" || !c.Time.Equal(time.Unix(1700000000, 0)) || c.Time.Location() != time.UTC {
		t.Errorf("fields: %+v", c)
	}
	if got[1].Parents != nil || got[1].Subject != "root" {
		t.Errorf("a root has no parent: %+v", got[1])
	}
}

func TestParseLogAcceptsSHA256Hashes(t *testing.T) {
	long := strings.Repeat("e", 64)
	got, err := parseLog(record(long, long, "a", "1", "s"), false)
	if err != nil || len(got) != 1 || got[0].Hash != long {
		t.Fatalf("%v %+v", err, got)
	}
}

func TestParseLogKeepsWhatTheRepositoryWrote(t *testing.T) {
	hostile := "esc\x1b[2Jbidi\u202e\xff not utf8\ttab"
	got, err := parseLog(record(h('a'), "", hostile, "1", hostile), false)
	if err != nil || got[0].Subject != hostile || got[0].Author != hostile {
		t.Fatalf("%v %+v", err, got)
	}
}

// What git did not print in the format asked for is refused as a whole.
func TestParseLogRefusesAnOutputThatIsNotTheFormat(t *testing.T) {
	bad := map[string]string{
		"hash too short":        record("abc", "", "a", "1", "s"),
		"hash not hex":          record(strings.Repeat("g", 40), "", "a", "1", "s"),
		"upper-case hash":       record(strings.Repeat("A", 40), "", "a", "1", "s"),
		"parent not hex":        record(h('a'), "zz", "a", "1", "s"),
		"two spaces in parents": record(h('a'), h('b')+"  "+h('c'), "a", "1", "s"),
		"date not a number":     record(h('a'), "", "a", "yesterday", "s"),
		"a field missing":       h('a') + "\x00" + "\x00a\x001\x00",
		"six fields":            record(h('a'), "", "a", "1", "s") + "stray\x00",
		"a record cut":          record(h('a'), "", "a", "1", "s") + h('b') + "\x00",
		"no terminator":         strings.TrimSuffix(record(h('a'), "", "a", "1", "s"), "\x00"),
	}
	for name, out := range bad {
		t.Run(name, func(t *testing.T) {
			got, err := parseLog(out, false)
			if !errors.Is(err, ErrUnexpectedOutput) || got != nil {
				t.Errorf("got %d commits, err %v; want ErrUnexpectedOutput and nothing", len(got), err)
			}
		})
	}
}

// A command stopped at the cap ends mid-record: the whole records are the page, the half one is
// dropped.
func TestParseLogDropsTheRecordACutLeftHalfWritten(t *testing.T) {
	whole := record(h('a'), "", "a", "1", "one") + record(h('b'), "", "a", "1", "two")
	third := record(h('c'), "", "a", "1", "partial subj")
	// every place the third record can be cut at, from nothing to everything but its last NUL
	for n := 0; n < len(third); n++ {
		got, err := parseLog(whole+third[:n], true)
		if err != nil || len(got) != 2 {
			t.Fatalf("cut at %d: %d commits, err %v", n, len(got), err)
		}
	}
	// a cut that falls just after a record keeps it
	got, err := parseLog(whole+third, true)
	if err != nil || len(got) != 3 {
		t.Errorf("whole output marked cut: %d commits, err %v", len(got), err)
	}
}

func TestParseLogOfNothingIsNothing(t *testing.T) {
	got, err := parseLog("", false)
	if err != nil || len(got) != 0 {
		t.Fatalf("%v %v", err, got)
	}
}

func FuzzParseLog(f *testing.F) {
	f.Add(record(h('a'), h('b'), "a", "1", "s")+record(h('b'), "", "b", "2", "t"), false)
	f.Add(record(h('a'), "", "a", "1", "s")+h('b')+"\x00", true)
	f.Add("\x00\x00\x00\x00\x00\x00", false)
	f.Fuzz(func(t *testing.T, out string, truncated bool) {
		got, err := parseLog(out, truncated)
		if err != nil {
			if !errors.Is(err, ErrUnexpectedOutput) || got != nil {
				t.Fatalf("an error must be ErrUnexpectedOutput with nothing: %v %v", err, got)
			}
			return
		}
		for _, c := range got {
			if !isHash(c.Hash) {
				t.Fatalf("hash %q", c.Hash)
			}
			for _, p := range c.Parents {
				if !isHash(p) {
					t.Fatalf("parent %q", p)
				}
			}
		}
	})
}
