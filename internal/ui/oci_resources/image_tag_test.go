package ociresources

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/imagepull"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-49 (DEVDESK-860): `N` on an image asks what to do with it, Run container (the launch
// form, unchanged) or Add tag (a second name for the same image, `docker tag`).
//
// Decisions these tests hold (the story leaves them open, see the report):
//
//   - `N` opens a ChoiceModal-like question offering `Run container` then `Add tag`; the
//     test reaches a choice by moving to an end and back (left x6, right x idx), so it does
//     not depend on which button the modal focuses first;
//   - `Add tag` opens a one-field prompt that starts EMPTY and names the image; typing a
//     letter that is a shortcut (N, D, S, J, G, P, A) puts it in the field (Rule 111);
//   - the reference is validated by imagepull.ValidateReference, never by a copy of its rule:
//     the footer carries ITS sentence, at level Error, derived on every render, and the field
//     is underlined (Rule 140). Nothing reaches the engine for an invalid one;
//   - the argv is exactly `tag <image ID> <reference as typed>` on both engines; the ID is the
//     one of the row when N was pressed (frozen), not the row under the cursor at the submit;
//   - the engine is NOT asked anything before the `tag` (Update runs no engine call, and the
//     overwrite check reads the list the view holds); after it the list is read again;
//   - a reference another image already carries (`nginx` is `nginx:latest`, and the port of a
//     registry host is not a tag) opens a confirmation whose default is Cancel; a reference
//     the SAME image already carries says so at level Info and asks the engine nothing;
//   - the placeholder row of a pull greys N with the reason of the pull (Rule 130); a row
//     with no tag (`<none>:<none>`, `orphan:<none>`) can be tagged;
//   - an engine that cannot be asked says the fixed sentence of its class, any other failure
//     says a fixed sentence with no word of the engine.
//
// What the code does today (and these tests fail on): `N` opens the launch form directly.

const (
	tagAPI    = "a1a1a1a1a1a1" // api:v1, the image most tests tag
	tagNginx  = "b2b2b2b2b2b2" // nginx:latest AND nginx:1.27: two rows, one image
	tagCache  = "c3c3c3c3c3c3" // cache:v2
	tagNone   = "d4d4d4d4d4d4" // <none>:<none>
	tagOrphan = "e5e5e5e5e5e5" // orphan:<none>: a repository with no tag
	tagLocal  = "f6f6f6f6f6f6" // localhost:5000/web:latest
)

func tagImages() []docker.Image {
	return []docker.Image{
		{ID: tagAPI, Repository: "api", Tag: "v1"},
		{ID: tagNginx, Repository: "nginx", Tag: "latest"},
		{ID: tagNginx, Repository: "nginx", Tag: "1.27"},
		{ID: tagCache, Repository: "cache", Tag: "v2"},
		{ID: tagNone, Repository: "<none>", Tag: "<none>"},
		{ID: tagOrphan, Repository: "orphan", Tag: "<none>"},
		{ID: tagLocal, Repository: "localhost:5000/web", Tag: "latest"},
	}
}

// imageLsText is what `image ls --format` prints for images.
func imageLsText(images ...docker.Image) string {
	var b strings.Builder
	for _, img := range images {
		fmt.Fprintf(&b, "%s\t%s\t%s\t10MB\t2 days ago\n", img.ID, img.Repository, img.Tag)
	}
	return b.String()
}

// tagRig is the view on the Images tab with the fake engine behind it.
type tagRig struct {
	t    *testing.T
	m    Model
	fake *fakecli.Fake
	from int // journal length when the rig was built
}

// newTagRig installs the fake engine of shape: `tag` answers tagReply, the list read after it
// answers `after`, and every other argv the view may read answers nothing. An argv the
// scenario does not declare fails the test.
func newTagRig(t *testing.T, shape engine.Shape, tagReply fakecli.Reply, after []docker.Image) *tagRig {
	t.Helper()
	fake := engineWith(t, shape, fakeUsers{},
		anyOf(tagReply, "tag"),
		anyOf(fakecli.Reply{Stdout: imageLsText(after...)}, "image", "ls", "--format"),
	)
	return &tagRig{t: t, m: imagesModel(t, tagImages()...), fake: fake, from: len(fake.Invocations())}
}

// tagOK is the usual rig: the engine accepts the tag, and the list read afterwards is `after`.
func tagOK(t *testing.T, shape engine.Shape, after ...docker.Image) *tagRig {
	t.Helper()
	if len(after) == 0 {
		after = tagImages()
	}
	return newTagRig(t, shape, fakecli.Reply{}, after)
}

func (r *tagRig) selectID(id string) {
	r.t.Helper()
	r.m = selectImageID(r.t, r.m, id)
}

func (r *tagRig) selectName(name string) {
	r.t.Helper()
	r.m = feed(r.t, r.m, testutil.Key("home"))
	for range len(r.m.imageTable.Items()) + 1 {
		if img := r.m.getSelectedImage(); img != nil && img.Name() == name {
			return
		}
		r.m = feed(r.t, r.m, testutil.Key("down"))
	}
	r.t.Fatalf("could not select the image %q", name)
}

// press sends the keys one at a time and settles after each.
func (r *tagRig) press(keys ...string) {
	r.t.Helper()
	for _, k := range keys {
		var cmd tea.Cmd
		r.m, cmd = step(r.t, r.m, testutil.Key(k))
		r.m = settle(r.t, r.m, cmd)
	}
}

// typeText types s into whatever has the keyboard.
func (r *tagRig) typeText(s string) {
	r.t.Helper()
	r.m = feed(r.t, r.m, testutil.Type(s)...)
}

// choose moves to the idx-th action of the open question and presses enter.
func (r *tagRig) choose(idx int) {
	r.t.Helper()
	for range 6 {
		r.press("left")
	}
	for range idx {
		r.press("right")
	}
	r.press("enter")
}

const (
	choiceRun    = 0
	choiceAddTag = 1
)

// openPrompt is N then Add tag.
func (r *tagRig) openPrompt() {
	r.t.Helper()
	r.press(keymap.New)
	r.choose(choiceAddTag)
}

// submit presses enter and settles, after checking that the key itself asked the engine nothing
// (Rule 110: the tag and the re-read are the Cmd's).
func (r *tagRig) submit() {
	r.t.Helper()
	before := len(r.fake.Invocations())
	var cmd tea.Cmd
	r.m, cmd = step(r.t, r.m, testutil.Key("enter"))
	if got := len(r.fake.Invocations()); got != before {
		r.t.Errorf("enter called the engine inside Update: %+v", r.fake.Invocations()[before:])
	}
	r.m = settle(r.t, r.m, cmd)
}

// tag types ref into the prompt and submits it.
func (r *tagRig) tag(ref string) {
	r.t.Helper()
	r.typeText(ref)
	r.submit()
}

// calls is every invocation since the rig was built.
func (r *tagRig) calls() [][]string {
	var out [][]string
	for _, inv := range r.fake.Invocations()[r.from:] {
		out = append(out, inv.Args)
	}
	return out
}

// tags is the `tag` invocations since the rig was built.
func (r *tagRig) tags() [][]string {
	var out [][]string
	for _, args := range r.calls() {
		if len(args) > 0 && (args[0] == "tag" || (len(args) > 1 && args[0] == "image" && args[1] == "tag")) {
			out = append(out, args)
		}
	}
	return out
}

// wantTagged fails unless the engine ran exactly `tag <id> <ref>`, as its first call, once, then
// read the list again, and nothing destructive.
func (r *tagRig) wantTagged(id, ref string) {
	r.t.Helper()
	calls := r.calls()
	if len(calls) == 0 || !slices.Equal(calls[0], []string{"tag", id, ref}) {
		r.t.Fatalf("engine calls = %q, want the first to be exactly [tag %s %s]", calls, id, ref)
	}
	if got := r.tags(); len(got) != 1 {
		r.t.Errorf("%d tag calls %q, want exactly one", len(got), got)
	}
	read := false
	for _, args := range calls[1:] {
		if len(args) >= 2 && args[0] == "image" && args[1] == "ls" {
			read = true
		}
	}
	if !read {
		r.t.Errorf("the list was not read again after the tag: %q", calls)
	}
	if d := destructive(r.fake); len(d) != 0 {
		r.t.Errorf("a tag ran a destructive call: %q", d)
	}
}

func (r *tagRig) wantNoEngineCall() {
	r.t.Helper()
	if calls := r.calls(); len(calls) != 0 {
		r.t.Errorf("the engine was asked %q, want nothing", calls)
	}
}

func (r *tagRig) screen() string { return ansi.Strip(r.m.Render()) }

// asksWhichAction reports whether the N question is on screen.
func asksWhichAction(screen string) bool {
	return strings.Contains(screen, "Run container") && strings.Contains(screen, "Add tag")
}

// hasModalButtons reports whether a confirmation (Cancel/OK, or Yes/No) is on screen.
func hasModalButtons(screen string) bool {
	return strings.Contains(screen, "Cancel") || (strings.Contains(screen, "Yes") && strings.Contains(screen, "No"))
}

// footerLine is the last line of the footer, raw.
func tagFooterLine(m Model) string {
	lines := strings.Split(m.RenderFooter(180), "\n")
	return lines[len(lines)-1]
}

// footerAt returns the text of the footer line and fails when that line is not drawn at level.
func footerAt(t *testing.T, m Model, level sharedcomponents.Level) string {
	t.Helper()
	raw := tagFooterLine(m)
	text := strings.TrimSpace(ansi.Strip(raw))
	var fm sharedcomponents.FooterMessage
	if want := fm.View(180, sharedcomponents.Status{Text: text, Level: level}); raw != want {
		t.Errorf("the footer %q is not drawn at level %v", text, level)
	}
	return text
}

// ── Criterion 1: N asks ──────────────────────────────────────────────────────

func TestNOnAnImageOffersRunContainerThenAddTagAndAsksTheEngineNothing(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)

		var cmd tea.Cmd
		r.m, cmd = step(t, r.m, testutil.Key(keymap.New))
		r.m = settle(t, r.m, cmd)

		screen := r.screen()
		if !asksWhichAction(screen) {
			t.Fatalf("N did not offer Run container and Add tag:\n%s", screen)
		}
		if strings.Index(screen, "Run container") > strings.Index(screen, "Add tag") {
			t.Error("Add tag comes before Run container, the story lists Run container first")
		}
		if !hasModalButtons(screen) {
			t.Error("the question has no Cancel button")
		}
		if r.m.launchForm != nil {
			t.Error("N opened the launch form before the user chose it")
		}
		if !r.m.InEditMode() {
			t.Error("the question is open but InEditMode() is false: the router would take the keys")
		}
		r.wantNoEngineCall()
	})
}

func TestRunContainerOpensTheCurrentLaunchFormForTheImage(t *testing.T) {
	// The launch form reads the options cached for the image under HOME, which the whole
	// test process shares: another test's launch of api:v1 would make this one verify an
	// entrypoint through an engine call the rig does not declare.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)
		r.press(keymap.New)

		r.choose(choiceRun)

		if r.m.launchForm == nil {
			t.Fatalf("Run container opened no launch form:\n%s", r.screen())
		}
		if r.m.launchForm.image != "api:v1" {
			t.Errorf("the form is for %q, want api:v1", r.m.launchForm.image)
		}
		if got := r.tags(); len(got) != 0 {
			t.Errorf("Run container tagged the image: %q", got)
		}
		if asksWhichAction(r.screen()) {
			t.Error("the question is still on screen over the launch form")
		}
	})
}

func TestEscClosesTheQuestionAndNothingHappens(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)
		r.press(keymap.New, "esc")

		if asksWhichAction(r.screen()) || r.m.launchForm != nil || r.m.InEditMode() {
			t.Errorf("esc left something open:\n%s", r.screen())
		}
		r.wantNoEngineCall()
	})
}

func TestTheCancelButtonOfTheQuestionDoesNothing(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)
		r.press(keymap.New)
		for range 6 {
			r.press("right") // the far end is Cancel whatever the first focus was
		}
		r.press("enter")

		if asksWhichAction(r.screen()) || r.m.launchForm != nil {
			t.Errorf("Cancel left something open:\n%s", r.screen())
		}
		r.wantNoEngineCall()
	})
}

// ── Criterion 2: Add tag ─────────────────────────────────────────────────────

func TestAddTagOpensAnEmptyPromptThatAsksTheEngineNothing(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)

		r.openPrompt()

		screen := r.screen()
		if asksWhichAction(screen) {
			t.Fatalf("the question is still open after Add tag:\n%s", screen)
		}
		if r.m.launchForm != nil {
			t.Error("Add tag opened the launch form")
		}
		if !r.m.InEditMode() {
			t.Error("the prompt is open but InEditMode() is false")
		}
		if !strings.Contains(screen, "api:v1") {
			t.Errorf("the prompt does not name the image it tags:\n%s", screen)
		}
		if strings.Contains(r.m.Render(), curlyUnderline) {
			t.Error("the field is underlined before anything was submitted")
		}
		r.wantNoEngineCall()
	})
}

var validReferences = []string{
	"web:dev",
	"web",                                    // as typed: the engine adds latest
	"registry.example.com:5000/team/web:dev", // a registry host with a port
	"web:NDSGJPA",                            // the letters of the shortcuts are text in a field (Rule 111)
}

func TestAValidReferenceTagsTheImageByItsID(t *testing.T) {
	for _, ref := range validReferences {
		t.Run(ref, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				r := tagOK(t, shape)
				r.selectID(tagAPI)
				r.openPrompt()

				r.tag(ref)

				r.wantTagged(tagAPI, ref)
				if r.m.confirmModal != nil || r.m.launchForm != nil {
					t.Error("a tag with a fresh name opened a confirmation or the launch form")
				}
				if r.m.footer.IsSet() && r.m.footer.Level() != sharedcomponents.LevelInfo {
					t.Errorf("a tag that worked says %q at level %v", r.m.footer.Text(), r.m.footer.Level())
				}
			})
		})
	}
}

// The table shows the alias after the re-read: the same ID on a second row.
func TestTheTableShowsTheAliasAfterTheListIsReadAgain(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		after := append(tagImages(), docker.Image{ID: tagAPI, Repository: "web", Tag: "dev"})
		r := tagOK(t, shape, after...)
		r.selectID(tagAPI)
		r.openPrompt()

		r.tag("web:dev")

		var rows []string
		for _, row := range r.m.imageTable.Items() {
			if row.Image.ID == tagAPI {
				rows = append(rows, row.Image.Name())
			}
		}
		slices.Sort(rows)
		if want := []string{"api:v1", "web:dev"}; !slices.Equal(rows, want) {
			t.Errorf("rows of %s = %v, want %v", tagAPI, rows, want)
		}
	})
}

// A row with no tag is the main use: `<none>:<none>` and a repository with no tag can be named.
func TestARowWithNoTagCanBeTagged(t *testing.T) {
	for name, id := range map[string]string{"<none>:<none>": tagNone, "orphan:<none>": tagOrphan} {
		t.Run(name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				r := tagOK(t, shape)
				r.selectID(id)
				r.press(keymap.New)
				if !asksWhichAction(r.screen()) {
					t.Fatalf("N on %s opened no question (footer %q)", name, r.m.footer.Text())
				}
				r.choose(choiceAddTag)

				r.tag("restored:1")

				r.wantTagged(id, "restored:1")
			})
		})
	}
}

// Two rows, one image: the second name goes to the image, not to the row.
func TestTheSourceIsTheImageOfTheRowWhenAnImageHasTwoNames(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectName("nginx:1.27")
		r.openPrompt()

		r.tag("web:dev")

		r.wantTagged(tagNginx, "web:dev")
	})
}

// The image is the one N was pressed on: a refresh that moves the cursor, while the question or
// the prompt is open, changes nothing about what is tagged.
func TestTheImageIsFrozenWhenNIsPressed(t *testing.T) {
	// A list in another order, so the cursor lands on another image.
	reordered := func() []docker.Image {
		l := tagImages()
		slices.Reverse(l)
		return l
	}
	t.Run("while the question is open", func(t *testing.T) {
		eachEngine(t, func(t *testing.T, shape engine.Shape) {
			r := tagOK(t, shape)
			r.selectID(tagAPI)
			r.press(keymap.New)
			r.m = feed(t, r.m, ImagesListMsg{Images: reordered()})
			if sel := r.m.getSelectedImage(); sel == nil || sel.ID == tagAPI {
				t.Skip("setup: the refresh did not move the cursor off the image")
			}

			r.choose(choiceAddTag)
			r.tag("web:dev")

			r.wantTagged(tagAPI, "web:dev")
		})
	})
	t.Run("while the prompt is open", func(t *testing.T) {
		eachEngine(t, func(t *testing.T, shape engine.Shape) {
			r := tagOK(t, shape)
			r.selectID(tagAPI)
			r.openPrompt()
			r.m = feed(t, r.m, ImagesListMsg{Images: reordered()})

			r.tag("web:dev")

			r.wantTagged(tagAPI, "web:dev")
		})
	})
}

// A name from the engine is drawn through Printable: a bidi override of a repository name does
// not reach the question or the prompt.
func TestTheNameOfTheImageIsDrawnThroughPrintable(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.m = feed(t, r.m, ImagesListMsg{Images: []docker.Image{{ID: tagAPI, Repository: "api\u202e", Tag: "v1"}}})
		r.selectID(tagAPI)

		r.press(keymap.New)
		if s := r.m.Render(); strings.Contains(s, "\u202e") {
			t.Errorf("the question draws a bidi override:\n%q", s)
		}
		r.choose(choiceAddTag)
		if s := r.m.Render(); strings.Contains(s, "\u202e") {
			t.Errorf("the prompt draws a bidi override:\n%q", s)
		}
	})
}

func TestEscOnThePromptTagsNothingAndClosesIt(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)
		r.openPrompt()
		r.typeText("web:dev")

		r.press("esc")

		if r.m.InEditMode() || asksWhichAction(r.screen()) {
			t.Errorf("esc left the prompt open:\n%s", r.screen())
		}
		r.wantNoEngineCall()
	})
}

// ── Criterion 4: an invalid reference ────────────────────────────────────────

var invalidReferences = []struct{ name, ref string }{
	{"empty", ""},
	{"a space", "my image"},
	{"a no-break space", "my\u00a0image"},
	{"starts with a dash", "-x"},
	{"an option with a value", "--privileged=true"},
	{"an at sign that is not a digest", "web@evil"},
}

func TestAnInvalidReferenceIsUnderlinedAndSaidInTheFooterAndReachesNoEngine(t *testing.T) {
	for _, tt := range invalidReferences {
		t.Run(tt.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				want := imagepull.ValidateReference(tt.ref)
				if want == nil {
					t.Fatalf("setup: ValidateReference(%q) accepts it", tt.ref)
				}
				r := tagOK(t, shape)
				r.selectID(tagAPI)
				r.openPrompt()

				r.tag(tt.ref)

				if !strings.Contains(r.m.Render(), curlyUnderline) {
					t.Errorf("the field is not underlined (Rule 140):\n%s", r.screen())
				}
				if got := footerAt(t, r.m, sharedcomponents.LevelError); got != want.Error() {
					t.Errorf("footer = %q, want the sentence of imagepull.ValidateReference, %q", got, want.Error())
				}
				if !r.m.InEditMode() || asksWhichAction(r.screen()) {
					t.Error("the prompt did not stay open for the user to correct")
				}
				r.wantNoEngineCall()
			})
		})
	}
}

// The error is derived on every render: correcting the value clears the underline and the line.
func TestCorrectingTheReferenceClearsTheUnderlineAndTheFooter(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)
		r.openPrompt()
		r.tag("my image")
		if !strings.Contains(r.m.Render(), curlyUnderline) {
			t.Fatal("setup: the refused submit did not underline the field")
		}

		for range len(" image") {
			r.press("backspace")
		}

		if strings.Contains(r.m.Render(), curlyUnderline) {
			t.Error("the underline is still there after the value became valid")
		}
		if text := strings.TrimSpace(ansi.Strip(tagFooterLine(r.m))); text == imagepull.ValidateReference("my image").Error() {
			t.Errorf("the footer still says %q", text)
		}
		r.submit()
		r.wantTagged(tagAPI, "my")
	})
}

// ── Criterion 3: a name another image already carries ────────────────────────

func TestAReferenceAnotherImageCarriesAsksFirstAndCancelIsTheDefault(t *testing.T) {
	cases := []struct{ name, source, ref string }{
		{"the same name", tagAPI, "cache:v2"},
		{"a name without a tag is latest", tagAPI, "nginx"},
		{"a registry port is not a tag", tagAPI, "localhost:5000/web"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				r := tagOK(t, shape)
				r.selectID(tt.source)
				r.openPrompt()

				r.tag(tt.ref)

				screen := r.screen()
				if !strings.Contains(screen, tt.ref) || !hasModalButtons(screen) {
					t.Fatalf("no confirmation naming %q:\n%s", tt.ref, screen)
				}
				r.wantNoEngineCall()

				// The default button is Cancel: enter alone must not tag.
				r.press("enter")
				if got := r.tags(); len(got) != 0 {
					t.Fatalf("enter on the default button overwrote the tag: %q", got)
				}
			})
		})
	}
}

func TestEscOnTheOverwriteConfirmationTagsNothing(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)
		r.openPrompt()
		r.tag("cache:v2")

		r.press("esc")

		r.wantNoEngineCall()
	})
}

func TestConfirmingTheOverwriteTagsTheImageOnce(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)
		r.openPrompt()
		r.tag("cache:v2")
		r.wantNoEngineCall()

		r.press("left", "enter") // a move off the default button, then enter

		r.wantTagged(tagAPI, "cache:v2")
	})
}

// A name nothing carries asks nothing, even when it looks like one: `orphan` is `orphan:latest`,
// and the row `orphan:<none>` carries no tag at all.
func TestANameNothingCarriesIsTaggedWithoutAsking(t *testing.T) {
	for _, ref := range []string{"orphan", "cache:v3", "nginx:1.28", "localhost:5000/web:dev"} {
		t.Run(ref, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				r := tagOK(t, shape)
				r.selectID(tagAPI)
				r.openPrompt()

				r.tag(ref)

				r.wantTagged(tagAPI, ref)
			})
		})
	}
}

// The same image already carries the name: nothing to do, and the engine is not asked.
func TestANameTheSameImageAlreadyCarriesIsSaidAndAsksTheEngineNothing(t *testing.T) {
	cases := []struct{ name, source, ref string }{
		{"the name of the row", tagAPI, "api:v1"},
		{"the other name of an image with two", tagNginx, "nginx:1.27"},
		{"a name without a tag is latest", tagNginx, "nginx"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				r := tagOK(t, shape)
				r.selectID(tt.source)
				r.openPrompt()

				r.tag(tt.ref)

				text := footerAt(t, r.m, sharedcomponents.LevelInfo)
				if !strings.Contains(strings.ToLower(text), "already has this tag") {
					t.Errorf("footer = %q, want it to say the image already has this tag", text)
				}
				if hasModalButtons(r.screen()) {
					t.Error("a confirmation opened for a tag the image already has")
				}
				r.wantNoEngineCall()
			})
		})
	}
}

// ── Rule 130: what N does on a row that cannot be tagged ─────────────────────

func TestNIsGreyedOnThePlaceholderRowOfAPullAndSaysWhy(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.m = pulling(t, r.m, "registry.example.com/new:v1")
		r.m = feed(t, r.m, testutil.Key("home"))
		for range len(r.m.imageTable.Items()) {
			if row, ok := r.m.imageTable.Selected(); ok && row.RawName == "registry.example.com/new:v1" {
				break
			}
			r.m = feed(t, r.m, testutil.Key("down"))
		}
		if row, ok := r.m.imageTable.Selected(); !ok || row.Image.ID != "" {
			t.Fatal("setup: the placeholder row is not selected")
		}

		if !testutil.ShortcutDisabled(r.m.GetShortcuts(), keymap.New) {
			t.Error("N is not greyed on the placeholder row of a pull")
		}
		// Not settled: the footer's own timer would clear the line the test reads.
		r.m, _ = step(t, r.m, testutil.Key(keymap.New))

		footerIs(t, r.m, sharedcomponents.LevelWarning, reasonImagePulling)
		if asksWhichAction(r.screen()) || r.m.launchForm != nil {
			t.Error("N opened something on the placeholder row of a pull")
		}
		r.wantNoEngineCall()
	})
}

// Characterization (it passes today, and must keep passing): with no row N says so and opens nothing.
func TestNWithNoImageSaysSoAndOpensNothing(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.m = feed(t, r.m, ImagesListMsg{Images: nil})

		// Not settled: the footer's own timer would clear the line the test reads.
		r.m, _ = step(t, r.m, testutil.Key(keymap.New))

		footerIs(t, r.m, sharedcomponents.LevelWarning, reasonNoImage)
		if asksWhichAction(r.screen()) || r.m.launchForm != nil {
			t.Error("N opened something with no image selected")
		}
		r.wantNoEngineCall()
	})
}

func TestNOnAnImageBeingScannedKeepsItsReasonAndOpensNoQuestion(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)
		r.m = scanning(t, r.m, "api:v1")

		// Not settled: the footer's own timer would clear the line the test reads.
		r.m, _ = step(t, r.m, testutil.Key(keymap.New))

		footerIs(t, r.m, sharedcomponents.LevelWarning, reasonImageScanned)
		if asksWhichAction(r.screen()) {
			t.Error("N opened the question on an image being scanned")
		}
		r.wantNoEngineCall()
	})
}

func TestNOnTheLayersLevelOpensNoQuestion(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, fake := layersOf(t, shape, 180, fakecli.Reply{Stdout: nginxLayers()})
		journal := len(fake.Invocations())

		next, _ := step(t, m, testutil.Key(keymap.New))

		if asksWhichAction(ansi.Strip(next.Render())) {
			t.Error("N opened the question over the Layers level")
		}
		if got := len(fake.Invocations()); got != journal {
			t.Errorf("N asked the engine: %+v", fake.Invocations()[journal:])
		}
	})
}

// ── The engine says no ───────────────────────────────────────────────────────

// An engine that cannot be asked is said with the fixed sentence of its class (OC-24), whichever
// words it used, and none of them reaches the screen.
func TestATagTheEngineCannotRunSaysTheFixedSentenceOfItsClass(t *testing.T) {
	var probes []engineProbe
	probes = append(probes, probesUnreachable...)
	probes = append(probes, probesPermission...)
	probes = append(probes, trapped[:2]...)
	for _, p := range probes {
		t.Run(p.String(), func(t *testing.T) {
			shape := pinEngine(t, p.tool)
			r := newTagRig(t, shape, fakecli.Reply{Exit: p.exit, Stderr: p.stderr}, tagImages())
			r.selectID(tagAPI)
			r.openPrompt()

			r.typeText("web:dev")
			var cmd tea.Cmd
			r.m, cmd = step(t, r.m, testutil.Key("enter"))
			r.m = drive(t, r.m, cmd)

			if got := r.tags(); len(got) != 1 {
				t.Fatalf("%d tag calls %q, want exactly one", len(got), got)
			}
			screen := ansi.Strip(r.m.Render()) + "\n" + ansi.Strip(r.m.RenderFooter(180))
			if got := footerAt(t, r.m, sharedcomponents.LevelError); got != p.want {
				t.Errorf("footer = %q, want %q", got, p.want)
			}
			for _, fragment := range neverOnScreen {
				if strings.Contains(screen, fragment) {
					t.Errorf("the screen holds %q:\n%s", fragment, screen)
				}
			}
		})
	}
}

// Any other failure says a fixed sentence at level Error: not one word of the engine.
func TestAnyOtherTagFailureSaysAFixedSentenceWithNoEngineText(t *testing.T) {
	probes := append([]engineProbe{}, probesUnknown...)
	probes = append(probes, trapped[2])
	probes = append(probes, engineProbe{"no such image", engine.Docker, 1, "Error response from daemon: No such image: canary-image\n", ""})
	for _, p := range probes {
		t.Run(p.String(), func(t *testing.T) {
			shape := pinEngine(t, p.tool)
			r := newTagRig(t, shape, fakecli.Reply{Exit: p.exit, Stderr: p.stderr}, tagImages())
			r.selectID(tagAPI)
			r.openPrompt()

			r.typeText("web:dev")
			var cmd tea.Cmd
			r.m, cmd = step(t, r.m, testutil.Key("enter"))
			r.m = drive(t, r.m, cmd)

			text := footerAt(t, r.m, sharedcomponents.LevelError)
			if text == "" {
				t.Fatal("a failed tag says nothing")
			}
			screen := ansi.Strip(r.m.Render()) + "\n" + ansi.Strip(r.m.RenderFooter(180))
			for _, fragment := range append([]string{"No such image", "daemon", "exploded"}, neverOnScreen...) {
				if strings.Contains(screen, fragment) {
					t.Errorf("the screen holds %q:\n%s", fragment, screen)
				}
			}
		})
	}
}

// A binary that is absent is the sentence of its class too, found before any tag.
func TestATagWithNoEngineBinarySaysItIsNotFound(t *testing.T) {
	want := map[string]string{engine.Docker: sentenceDockerNotFound, engine.Podman: sentencePodmanNotFound}
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := imagesModel(t, tagImages()...)
		testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
		m = selectImageID(t, m, tagAPI)
		noDocker(t)
		r := &tagRig{t: t, m: m}
		r.openPrompt()

		r.typeText("web:dev")
		var cmd tea.Cmd
		r.m, cmd = step(t, r.m, testutil.Key("enter"))
		r.m = drive(t, r.m, cmd)

		if got := footerAt(t, r.m, sharedcomponents.LevelError); got != want[shape.Name] {
			t.Errorf("footer = %q, want %q", got, want[shape.Name])
		}
	})
}

// ── Help and shortcuts (Rule 114, Rule 130) ──────────────────────────────────

func TestTheKeySetOfTheImagesTabIsUnchangedAndOnlyNChangesItsDescription(t *testing.T) {
	want := []string{"tab", "enter", "N", "S", "D", "J", "→", "G", "B", "A", "P", ".", "/", "u", "d", "z", "ctrl+r", "?"}
	m := loadedModel(t)
	if got := testutil.ShortcutKeys(m.GetShortcuts()); !slices.Equal(got, want) {
		t.Errorf("keys = %q, want %q", got, want)
	}
	for _, s := range m.GetShortcuts() {
		if s.Key != keymap.New {
			continue
		}
		if s.Description == "Launch" || !strings.Contains(strings.ToLower(s.Description), "tag") {
			t.Errorf("N is described %q, want a description that says it also adds a tag", s.Description)
		}
	}
}

func TestTheHelpOfNSaysBothActions(t *testing.T) {
	n := bindingByLabel(t, loadedModel(t).GetHelpContent(), keymap.New+" (Images)")
	if len(n) != 1 {
		t.Fatalf("%d bindings for N (Images), want 1", len(n))
	}
	for _, word := range []string{"Run container", "Add tag", "Cancel"} {
		if !strings.Contains(n[0].Description, word) {
			t.Errorf("the help of N does not say %q: %q", word, n[0].Description)
		}
	}
}

// Every state the keys go through advertises esc (and the prompt enter), enabled, so the footer
// header never leaves the user without a way out.
func TestTheQuestionAndThePromptAdvertiseTheirKeys(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)
		r.press(keymap.New)
		if !testutil.ShortcutEnabled(r.m.GetShortcuts(), "esc") || !testutil.ShortcutEnabled(r.m.GetShortcuts(), "enter") {
			t.Errorf("the question advertises %q, want enter and esc enabled", testutil.ShortcutKeys(r.m.GetShortcuts()))
		}
		r.choose(choiceAddTag)
		if !testutil.ShortcutEnabled(r.m.GetShortcuts(), "esc") || !testutil.ShortcutEnabled(r.m.GetShortcuts(), "enter") {
			t.Errorf("the prompt advertises %q, want enter and esc enabled", testutil.ShortcutKeys(r.m.GetShortcuts()))
		}
	})
}
