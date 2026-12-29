package gitview

import (
	"context"
	"errors"
	"fmt"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/viewer"
)

// The diff of a file or of a commit, shown in the document viewer. The view asks for it with `enter`
// and gives the viewer a DiffSource; the viewer loads it in its own Cmd, so reading a diff never
// freezes either of them, and `esc` in the viewer cancels a read still running (viewer.Cancellable).

// diffReader reads the text of a diff: gitread.ReadDiff in production, a function a test counts.
type diffReader func(ctx context.Context, repo string, req gitread.DiffRequest) (gitread.Diff, error)

// maxDiffNameCells cuts the name of the document, which the viewer shows in its title and its footer,
// the area it is read from included.
const maxDiffNameCells = 60

// The notes of a diff, shown in the footer of the viewer while the document is open. Fixed sentences:
// none holds a word of the repository.
const (
	// noteDiffRaw says the diff is the one of the content as it is. The Read profile never runs an
	// external diff program or a textconv filter, whatever the repository configures, and the view
	// does not read the configuration to know whether one is set, so it says it every time.
	noteDiffRaw = "External diff and textconv are disabled"
	// noteDiffEmpty is a diff with nothing in it: a file that went back to what it was since the list
	// was read, or a commit that changed no file.
	noteDiffEmpty = "No differences"
	// noteDiffWholeCut follows the cut of a whole-file diff: the lines that changed may be past it, which
	// the same diff with only the changed lines would show. The key is the viewer's (`a`, viewer.Expandable).
	noteDiffWholeCut = "changes may be below the cut — a shows them"
)

// diffCutNote says where a diff that is longer than the cap stops.
func diffCutNote(lines int) string { return fmt.Sprintf("diff truncated at %d lines", lines) }

// DiffSource is the viewer.Source of one diff. It holds a copy of what the read needs (Rule 110) and
// reads when the viewer asks, on the viewer's Cmd, under a context of its own that Cancel ends.
//
// The text is made drawable here, before the viewer sees it (viewer.Visible): what a diff shows is what a
// repository holds, so an escape sequence, a bidirectional mark or a carriage return is shown as what it
// is and never acted on, and a line that ends in a carriage return says so.
type DiffSource struct {
	repo string
	req  gitread.DiffRequest
	name string
	read diffReader

	ctx    context.Context
	cancel context.CancelFunc
}

var (
	_ viewer.Source         = (*DiffSource)(nil)
	_ viewer.Annotated      = (*DiffSource)(nil)
	_ viewer.Cancellable    = (*DiffSource)(nil)
	_ viewer.Expandable     = (*DiffSource)(nil)
	_ viewer.HeaderFoldable = (*DiffSource)(nil)
)

// newDiffSource builds the source of a diff. The context is its own and not the view's: the viewer is
// on screen while the view is not, and a refresh of the view must not end the read.
func newDiffSource(repo string, req gitread.DiffRequest, name string, read diffReader) *DiffSource {
	ctx, cancel := context.WithCancel(context.Background())
	return &DiffSource{repo: repo, req: req, name: name, read: read, ctx: ctx, cancel: cancel}
}

// WholeFile says whether the diff shows every line of each file or only the changed ones with their context.
func (s *DiffSource) WholeFile() bool { return s.req.WholeFile }

// WithWholeFile is the same diff read the other way. It returns a source rather than changing this one,
// as WithTimestamps does: a command may hold this one (Rule 110), and the viewer keeps it until the other
// reading has arrived, so a failed one leaves it usable.
func (s *DiffSource) WithWholeFile(on bool) viewer.Source {
	req := s.req
	req.WholeFile = on
	return newDiffSource(s.repo, req, s.name, s.read)
}

// FileHeaders says how the viewer folds the file headers of this diff.
func (s *DiffSource) FileHeaders() viewer.FileHeaderMode {
	if s.req.Path != "" {
		return viewer.FileHeadersOneFile
	}
	return viewer.FileHeadersPerFile
}

// Name is what the viewer's title and footer call the document: a path or a hash made drawable and
// cut, with the area it is read from.
func (s *DiffSource) Name() string { return s.name }

// Kind is declared: a diff is never detected.
func (s *DiffSource) Kind() viewer.Kind { return viewer.KindDiff }

// Load is the text of the diff. The viewer reads LoadAnnotated; Load is the interface's.
func (s *DiffSource) Load() ([]byte, error) {
	data, _, err := s.LoadAnnotated()
	return data, err
}

// LoadAnnotated reads the diff and says what the reading did not show whole.
func (s *DiffSource) LoadAnnotated() ([]byte, []string, error) {
	d, err := s.read(s.ctx, s.repo, s.req)
	if err != nil {
		return nil, nil, newDiffError(err)
	}
	var notes []string
	if d.Truncated {
		notes = append(notes, diffCutNote(d.Lines))
		if s.req.WholeFile {
			notes = append(notes, noteDiffWholeCut)
		}
	}
	if d.Text == "" {
		notes = append(notes, noteDiffEmpty)
	}
	notes = append(notes, noteDiffRaw)
	return []byte(viewer.Visible(d.Text)), notes, nil
}

// Cancel ends the read, if one is running. It is safe to call twice and after the read ended.
//
// The viewer calls it on `esc`. A viewer left any other way (a command of the palette, another view)
// or replaced by another document does not: the router offers no hook for that, and the read ends by
// itself at the executor's timeout for the Read profile (30 s) at the latest, its answer landing in a
// viewer nobody looks at.
func (s *DiffSource) Cancel() { s.cancel() }

// diffError is a failed read of a diff. The sentence is fixed (UserMessage, the one the viewer's
// footer says); git's own words, made drawable, are in the log only (LogText).
type diffError struct {
	sentence string
	err      error
}

func newDiffError(err error) *diffError {
	return &diffError{sentence: diffFailure(err), err: err}
}

func (e *diffError) Error() string       { return e.sentence }
func (e *diffError) UserMessage() string { return e.sentence }
func (e *diffError) Unwrap() error       { return e.err }
func (e *diffError) LogText() string     { return gitgraph.Drawable(logText(e.err)) }

// diffFailure is the sentence a failed diff is shown with: a fixed one for the refusals the read makes
// before it starts anything, else the first line of git's, drawable and cut (a path git cannot open on
// Windows says so here).
func diffFailure(err error) string {
	switch {
	case errors.Is(err, gitread.ErrWouldFetch):
		return reasonDiffNeedsRemote.Text
	case errors.Is(err, gitread.ErrInvalidRequest):
		return "Cannot show this diff"
	}
	return "Cannot read this diff — " + causeOf(err)
}

// diffName is the name of the document: what is compared, made drawable (the path is whatever the
// repository holds) and cut at its end, where the file name is, then where it is read from.
func diffName(subject, from string) string {
	return cutTail(components.Printable(subject), maxDiffNameCells-len(from)-1) + " " + from
}
