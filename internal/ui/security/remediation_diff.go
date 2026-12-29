package security

import (
	"context"
	"fmt"
	"strings"

	"github.com/anthnel/devdesk/internal/patch"
	"github.com/anthnel/devdesk/internal/viewer"
)

// remediationDiffCaps are the git view's caps on a diff (gitread.MaxDiffLines, gitread.MaxDiffBytes),
// a variable so a test lowers them instead of filling them.
var remediationDiffCaps = struct{ lines, bytes int }{lines: 20000, bytes: 1 << 20}

const noteRemediationNoChanges = "No changes"

func remediationCutNote(lines int) string { return fmt.Sprintf("diff truncated at %d lines", lines) }

// remediationDiffSource is the change the chosen bases would make, as the viewer reads it: a diff
// computed by internal/patch from the files themselves, so it has no whole-file reading.
type remediationDiffSource struct {
	root    string
	changes []remediationChange
	ctx     context.Context
	cancel  context.CancelFunc
}

var (
	_ viewer.Source         = (*remediationDiffSource)(nil)
	_ viewer.Annotated      = (*remediationDiffSource)(nil)
	_ viewer.Cancellable    = (*remediationDiffSource)(nil)
	_ viewer.HeaderFoldable = (*remediationDiffSource)(nil)
)

// newRemediationDiffSource is built in Update with changes of its own (Rule 110).
func newRemediationDiffSource(root string, changes []remediationChange) *remediationDiffSource {
	ctx, cancel := context.WithCancel(context.Background())
	return &remediationDiffSource{root: root, changes: changes, ctx: ctx, cancel: cancel}
}

func (s *remediationDiffSource) Name() string { return "diff · base image bumps" }

func (s *remediationDiffSource) Kind() viewer.Kind { return viewer.KindDiff }

// FileHeaders draws a separator even for one file: the document name does not name it.
func (s *remediationDiffSource) FileHeaders() viewer.FileHeaderMode { return viewer.FileHeadersPerFile }

// Cancel stops a read still running; calling it twice is safe.
func (s *remediationDiffSource) Cancel() { s.cancel() }

func (s *remediationDiffSource) Load() ([]byte, error) {
	body, _, err := s.LoadAnnotated()
	return body, err
}

// LoadAnnotated reads the files and computes the diff, cut at the caps, with what was cut or that
// there is nothing to change.
func (s *remediationDiffSource) LoadAnnotated() ([]byte, []string, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, nil, err
	}
	order, byFile := groupByFile(s.changes)
	var b strings.Builder
	for _, file := range order {
		if err := s.ctx.Err(); err != nil {
			return nil, nil, err
		}
		content, err := readDockerfile(s.root, file)
		if err != nil {
			return nil, nil, err
		}
		diff, err := patch.Unified(file, content, edits(byFile[file]))
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", file, err)
		}
		b.WriteString(diff)
	}
	text, lines, cut := viewer.BoundDiff(b.String(), remediationDiffCaps.bytes, remediationDiffCaps.lines)
	var notes []string
	switch {
	case cut:
		notes = []string{remediationCutNote(lines)}
	case text == "":
		notes = []string{noteRemediationNoChanges}
	}
	return []byte(viewer.Visible(text)), notes, nil
}
