package viewer

import (
	"os/exec"
	"path/filepath"
	"time"

	"github.com/anthnel/devdesk/internal/secretenv"
)

// Source is where a document came from, and it is carried rather than the bytes
// alone.
//
// The reason is everything the container logs pane could do that a byte slice
// cannot: reload, follow, re-fetch with timestamps. Those are properties of the
// *origin*, not of the pane — and a file gains from it too, since a document
// re-read after an external edit is the same question as a log re-fetched.
type Source interface {
	// Name is what the header shows.
	Name() string
	// Kind is what the producer declares. KindAuto lets the name and the
	// content decide, which is what a file browser passes.
	Kind() Kind
	// Load fetches the content. It runs on a Cmd's goroutine, never in Update
	// (Rule 110).
	Load() ([]byte, error)
}

// The three optional capabilities below are probed with a type assertion, the
// same way the router probes FooterView and FramelessView.
//
// Each is a *single* method on purpose. CLAUDE.md's warning about HeaderView is
// that a view supplying two of its four methods satisfies none of it and fails
// in silence; an interface with one method has no half-satisfied state to fall
// into. That is why these are three interfaces and not one with three methods.

// Timestamped is a source that can re-fetch with or without timestamps. It
// unlocks `t`.
type Timestamped interface {
	Source
	WithTimestamps(on bool) Source
}

// Expandable is a diff source that reads either every line of each file or only the changed lines with
// their context. It unlocks `a`.
type Expandable interface {
	Source
	// WholeFile says which of the two the source reads now.
	WholeFile() bool
	// WithWholeFile returns the same source reading the other way, and leaves this one as it is, still
	// able to read: a command may hold it (Rule 110), as with WithTimestamps, and the viewer keeps it
	// until the new one has read once, so a failed reading leaves the old diff and its words.
	WithWholeFile(on bool) Source
}

// Followable is a source worth re-reading on a clock. It unlocks `F`.
//
// It returns an interval rather than a command, and that is the whole of the
// fix. Following used to hand the terminal to `docker logs -f` through
// tea.ExecProcess, and there is no way out of that process but ctrl+c — which
// the suspended TUI does not intercept, so it killed DevDesk outright and left
// the terminal in whatever mode the child had put it in. Keys stopped answering
// afterwards. Observed, not theorised.
//
// A follow is therefore a re-read on a timer, inside the viewport, which is
// exactly what the ports tab already does with `ss`. The source names the
// cadence because only it knows what a read costs: a `docker logs --tail 500`
// is not a file stat.
//
// The trade is stated rather than discovered: this polls, it does not stream.
// A line can wait up to one interval, and a burst longer than the source's tail
// is missed between two reads. `V` still hands the whole thing to the pager,
// which does stream — and which the user leaves with `q` rather than ctrl+c.
type Followable interface {
	Source
	FollowInterval() time.Duration
}

// Pageable is a source that can be handed to the system pager. It unlocks `V`.
//
// It survives for logs alone, and deliberately: `less` handles a gigabyte and
// follows it, which a viewport holding the whole document in memory will never
// do. Every other pager path in the application is deleted by this view.
type Pageable interface {
	Source
	// PagerFeed returns the command whose combined output is paged, built as
	// an argv and not started: the viewer pipes it into the pager it resolved
	// itself (teaexec.Pipe), and no shell is involved. An error means the
	// source refuses to start it (a malformed container ID); nothing is
	// launched.
	PagerFeed() (*exec.Cmd, error)
}

// Maskable is a source whose content carries values that stay hidden until the
// reader asks for them (S9, OC-13). It unlocks `m`.
//
// The viewer keeps the bytes Load returned and shows what Mask makes of them:
// the masked text is the document, so what is drawn, searched and copied is one
// and the same text. Only the source knows which parts of its own format are
// sensitive, which is why the question is asked here and not answered by the
// viewer; the matcher (secretenv, from containers.sensitive_env) is handed in
// so a configured pattern applies everywhere the same way.
type Maskable interface {
	Source
	// Mask returns the content with every sensitive value replaced by a mask of
	// fixed length, and how many it replaced. An error means the content could
	// not be read well enough to be sure what it hides: the caller shows nothing
	// rather than the raw bytes. A nil matcher applies the default patterns.
	Mask(raw []byte, matcher *secretenv.Matcher) (masked []byte, count int, err error)
}

// MaskLabeled is a Maskable that names what it hides, when that is not an environment value
// (OC-44: a volume inspect hides the values of its options). The viewer says "Env" in its
// header and "environment values" in its footer unless the source answers.
type MaskLabeled interface {
	Maskable
	// MaskLabels returns the header key ("Options") and the singular noun the footer puts
	// before "values" ("option").
	MaskLabels() (header, noun string)
}

// Annotated is a source whose reading says something about what it returned
// that the document does not say itself: a diff cut at its cap, one with nothing
// in it, the fact that a setting of the repository was not applied. The notes
// are known only once the source was read, so they come with the content and not
// from a second call, and the viewer shows them in its footer for as long as the
// document is open (a state, not an event: no timer, Rule 128).
type Annotated interface {
	Source
	// LoadAnnotated is Load, plus the notes of that reading, in the order they
	// are shown. A note is one plain sentence; the viewer draws it as it is.
	LoadAnnotated() ([]byte, []string, error)
}

// Cancellable is a source whose reading can be stopped. The viewer calls Cancel
// when the user leaves the document, so a read that is still running (a git
// process, an engine call) ends with it instead of finishing for nobody. Cancel
// is safe to call at any time, more than once, and after the read ended.
type Cancellable interface {
	Source
	Cancel()
}

// FileHeaderMode is how the technical header of each file of a diff is shown.
type FileHeaderMode uint8

const (
	// FileHeadersShown draws the headers as git wrote them.
	FileHeadersShown FileHeaderMode = iota
	// FileHeadersOneFile is the diff of one file: its header is hidden.
	FileHeadersOneFile
	// FileHeadersPerFile is the diff of several files: each header is one separator row.
	FileHeadersPerFile
)

// HeaderFoldable is a diff source that says how its file headers fold.
type HeaderFoldable interface {
	FileHeaders() FileHeaderMode
}

// Pathed is a source backed by a real file on disk. It unlocks `O`, handing
// the path to the configured IDE — an inspect or a container log has nothing
// on disk an editor could open, so FileSource is the only implementer.
type Pathed interface {
	Source
	Path() string
}

// FileSource reads a file from disk. It is the workspaces view's source, and
// the only one in this package: the others know docker, and this package must
// not.
type FileSource struct {
	path string
}

// NewFileSource builds a source for a path on disk.
func NewFileSource(path string) FileSource {
	return FileSource{path: path}
}

func (s FileSource) Name() string { return filepath.Base(s.path) }

// Kind is KindAuto: a file browser does not know what it is opening, so the
// extension and then the content decide.
func (s FileSource) Kind() Kind { return KindAuto }

func (s FileSource) Load() ([]byte, error) { return ReadFile(s.path) }

// Path satisfies Pathed.
func (s FileSource) Path() string { return s.path }
