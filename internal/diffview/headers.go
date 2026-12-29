package diffview

import (
	"strconv"
	"strings"
)

// FileStatus is what a file header says happened to the file.
type FileStatus uint8

const (
	// StatusModified is a change of content, a rename or a copy; it may come with a change of mode.
	StatusModified FileStatus = iota
	StatusNew
	StatusDeleted
	// StatusMode is a change of mode with no change of content.
	StatusMode
)

// FileHeader is the recognised technical header of one file of a diff.
type FileHeader struct {
	// First and Last are the document lines of the header.
	First, Last int
	// Path is unquoted but not made drawable.
	Path             string
	Status           FileStatus
	OldMode, NewMode string
	// Empty is a new or deleted file with no content.
	Empty bool
	// Binary is the document line of `Binary files ... differ`, FirstHunk that of the first `@@`;
	// 0 when there is none.
	Binary, FirstHunk int
	// FirstHunkAtTop says the first hunk starts at the top of the file and names no section.
	FirstHunkAtTop bool
}

// The object names of the empty blob, SHA-1 and SHA-256.
const (
	emptySHA1   = "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"
	emptySHA256 = "473a0f4c3be8a93681a267e3b1e9a7dcda1185436fe141f7749120a303721813"
)

// headerKeys are the lines git writes between `diff --git` and the first hunk.
var headerKeys = [...]string{
	"new file mode ", "deleted file mode ", "old mode ", "new mode ", "similarity index ",
	"rename from ", "rename to ", "copy from ", "copy to ", "index ", "--- ", "+++ ",
}

// Headers returns the file headers of the sections it recognises. A section holding a line it does
// not know, or whose header is cut before its end, is left out, so it is shown as git wrote it.
func Headers(d *Doc) []FileHeader {
	var out []FileHeader
	for i := 0; i < len(d.Rows); i++ {
		if d.Rows[i].Kind != RowFile {
			continue
		}
		end := i + 1
		for end < len(d.Rows) && d.Rows[end].Kind == RowMeta {
			end++
		}
		var hunk *Row
		if end < len(d.Rows) && d.Rows[end].Kind == RowHunk {
			hunk = &d.Rows[end]
		}
		if h, ok := fileHeader(d.Rows[i], d.Rows[i+1:end], hunk); ok {
			out = append(out, h)
		}
		i = end - 1
	}
	return out
}

// fileHeader reads one section: its `diff` line, the lines under it and its first hunk, if any.
func fileHeader(file Row, meta []Row, hunk *Row) (FileHeader, bool) {
	names, isGit := strings.CutPrefix(file.Text, "diff --git ")
	if !isGit || len(meta) == 0 {
		return FileHeader{}, false
	}
	h := FileHeader{First: file.Doc, Last: file.Doc}
	values := make(map[string]string, len(meta))
	for _, r := range meta {
		if h.Binary != 0 {
			return FileHeader{}, false
		}
		if strings.HasPrefix(r.Text, "Binary files ") && strings.HasSuffix(r.Text, " differ") {
			h.Binary = r.Doc
			continue
		}
		key, value, ok := headerLine(r.Text)
		if _, twice := values[key]; !ok || twice {
			return FileHeader{}, false
		}
		values[key], h.Last = value, r.Doc
	}
	has := func(key string) bool { _, ok := values[key]; return ok }
	paired := func(a, b string) bool { return has(a) == has(b) }
	if !paired("old mode ", "new mode ") || !paired("rename from ", "rename to ") ||
		!paired("copy from ", "copy to ") || !paired("--- ", "+++ ") ||
		has("similarity index ") != (has("rename to ") || has("copy to ")) {
		return FileHeader{}, false
	}

	h.OldMode, h.NewMode = values["old mode "], values["new mode "]
	blob := ""
	switch oldID, newID, ok := blobs(values["index "]); {
	case has("index ") && !ok:
		return FileHeader{}, false
	case has("new file mode "):
		h.Status, blob = StatusNew, newID
	case has("deleted file mode "):
		h.Status, blob = StatusDeleted, oldID
	case has("old mode ") && !has("index "):
		h.Status = StatusMode
	}
	if (h.Status == StatusNew || h.Status == StatusDeleted) && !has("index ") {
		return FileHeader{}, false
	}
	if hunk != nil {
		h.FirstHunk, h.FirstHunkAtTop = hunk.Doc, atTop(hunk.Text)
	}
	// a hunk says there is content, whatever the object name starts like
	h.Empty = hunk == nil && len(blob) >= 4 && (strings.HasPrefix(emptySHA1, blob) || strings.HasPrefix(emptySHA256, blob))
	// content that changed is shown by a hunk or a binary line
	if has("--- ") && hunk == nil || has("index ") && !has("--- ") && h.Binary == 0 && !h.Empty {
		return FileHeader{}, false
	}
	h.Path = headerPath(names, values)
	return h, h.Path != ""
}

func headerLine(line string) (key, value string, ok bool) {
	for _, k := range headerKeys {
		if v, found := strings.CutPrefix(line, k); found {
			return k, v, true
		}
	}
	return "", "", false
}

// blobs reads the two object names of `index a..b mode`.
func blobs(index string) (oldID, newID string, ok bool) {
	ids, _, _ := strings.Cut(index, " ")
	return strings.Cut(ids, "..")
}

func atTop(line string) bool {
	h, ok := parseHunkHeader(line)
	return ok && h.oldStart <= 1 && h.newStart <= 1 && len(strings.Fields(line)) == 4
}

// headerPath is the path of the file after the change, or before it for a deletion.
func headerPath(names string, values map[string]string) string {
	for _, key := range [...]string{"+++ ", "--- "} {
		if v, ok := values[key]; ok && v != "/dev/null" {
			return sidePath(strings.TrimSuffix(v, "\t"), key[:1])
		}
	}
	for _, key := range [...]string{"rename to ", "copy to "} {
		if v, ok := values[key]; ok {
			return unquote(v)
		}
	}
	return diffLinePath(names)
}

// sidePath unquotes the name of a `---` or `+++` line and drops its `a/` or `b/`.
func sidePath(name, sign string) string {
	prefix := "a/"
	if sign == "+" {
		prefix = "b/"
	}
	return strings.TrimPrefix(unquote(name), prefix)
}

// diffLinePath reads `a/X b/X`. Unquoted names hold spaces as they are, so only two equal halves
// can be told apart; a rename names its paths on lines of their own.
func diffLinePath(names string) string {
	var a, b string
	if strings.HasPrefix(names, `"`) {
		first, err := strconv.QuotedPrefix(names)
		if err != nil {
			return ""
		}
		a, b = unquote(first), unquote(strings.TrimPrefix(names[len(first):], " "))
	} else {
		half := len(names) / 2
		if len(names)%2 == 0 || names[half] != ' ' {
			return ""
		}
		a, b = names[:half], names[half+1:]
	}
	old, okA := strings.CutPrefix(a, "a/")
	path, okB := strings.CutPrefix(b, "b/")
	if !okA || !okB || old != path {
		return ""
	}
	return path
}

// unquote undoes git's C quoting of a name; a name that is not quoted is returned as it is.
func unquote(name string) string {
	if strings.HasPrefix(name, `"`) {
		if s, err := strconv.Unquote(name); err == nil {
			return s
		}
	}
	return name
}

// CodeLines says, by document line, which lines are a +, - or context line of a hunk.
func (d *Doc) CodeLines() []bool {
	out := make([]bool, d.Lines+1)
	for i := range d.Rows {
		for _, c := range [...]Cell{d.Rows[i].Old, d.Rows[i].New} {
			if c.Kind == CellContext || c.Kind == CellAdded || c.Kind == CellDeleted {
				out[c.Doc] = true
			}
		}
	}
	return out
}
