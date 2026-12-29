package viewer

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// View is the Bubble Tea v2 face of Render: the content only. The terminal
// state (alternate screen, colours) belongs to whoever owns the program.
func (m Model) View() tea.View { return tea.NewView(m.Render()) }

// Render renders whichever half is on screen.
func (m Model) Render() string {
	contentStyle := lipgloss.NewStyle().Background(theme.ColorBackground).PaddingLeft(1)

	switch {
	case m.loading && !m.hasDocument():
		// The load says so in the footer, with the activity dot. Nothing is shown here
		// because there is nothing yet to show — and a reload keeps the
		// document on screen rather than blanking it, which is the case below.
		return ""
	case !m.hasDocument():
		return contentStyle.Render(theme.HelpStyle.Render("\nNothing open\n\nOpen a file from workspaces, or inspect a container."))
	case m.display == displayTree:
		return m.tree.View()
	default:
		return m.textViewport.View()
	}
}

// GetFooterHeight is Rule 124's budget: an empty line and an info line, plus the
// filter bar when it is showing.
//
// The go-to-line prompt shares that slot with the filter bar and the two never
// hold it at once, so the height is the same whichever is there — which is what
// keeps the pane from resizing under the reader when the prompt opens over an
// active search.
func (m Model) GetFooterHeight() int {
	return 2 + m.barHeight()
}

func (m Model) barHeight() int {
	if m.gotoActive {
		return 2
	}
	return m.bar.ExtraHeight()
}

// RenderFooter draws the bar and the one line of state.
func (m Model) RenderFooter(width int) string {
	var parts []string
	switch {
	case m.gotoActive:
		parts = append(parts, m.renderGotoBar(width))
	case m.bar.IsVisible():
		parts = append(parts, m.bar.View())
	}
	parts = append(parts, theme.EmptyLineBg(width), m.footer.View(width, m.status()))
	return strings.Join(parts, "\n")
}

// status is what the view derives on every frame: the read, reported here so
// the pane does not swap itself for a message.
func (m Model) status() components.Status {
	if m.loading {
		return components.Status{Text: "Loading " + m.Name() + "...", Activity: true}
	}
	// Following is a state, not an event, so it is derived here rather than
	// posted as a footer message — one would expire after three seconds while
	// the pane went on refreshing (Rule 128). It is also the only thing on
	// screen saying the document is live: the reads themselves are deliberately
	// silent, because an activity dot blinking every two seconds would read as
	// something going wrong with the thing that is working.
	if m.following {
		return components.Status{Text: "Following — " + keymap.Fetch + " to stop"}
	}
	// What the source said about its reading is a state too, for the same reason.
	// The notes are fixed sentences of the source, never text of the document.
	var parts []string
	if note := m.columnsNote(); note != "" {
		parts = append(parts, note)
	}
	if m.fold.note != "" {
		parts = append(parts, m.fold.note)
	}
	return components.Status{Text: strings.Join(append(parts, m.notes...), " · ")}
}

// ── HeaderView ───────────────────────────────────────────────────────────────
//
// All four methods. The router probes for the interface as a whole and falls
// back in silence, so a view supplying two of them renders an empty title with
// nothing to say why — which is what happened to the configuration view.

func (m Model) GetTitle() string {
	if name := m.Name(); name != "" {
		return theme.IconCodeFile + " Viewer · " + name
	}
	return theme.IconCodeFile + " Viewer"
}

func (m Model) GetIcon() string { return "" }

func (m Model) GetHeaderInfo(context string) []shortcut.HeaderInfo {
	info := []shortcut.HeaderInfo{
		{Key: "Context", Value: context, Style: theme.HeaderValueStyle},
		{Key: "Format", Value: m.formatLabel(), Style: theme.HeaderValueStyle},
	}
	if !m.hasDocument() {
		return info
	}
	if m.structured() && m.display == displayTree {
		info = append(info, shortcut.HeaderInfo{
			Key: "Nodes", Value: fmt.Sprintf("%d", m.doc.NodeCount()), Style: theme.HeaderValueStyle,
		})
	} else {
		info = append(info, shortcut.HeaderInfo{
			Key: "Lines", Value: m.lineCount(), Style: theme.HeaderValueStyle,
		})
	}
	// The state of the values and how many are concerned, for a document that
	// can hide some: the footer says it for three seconds, this keeps it.
	// Revealed is the one that is flagged: it is the state in which a screenshot
	// leaks.
	if _, ok := m.maskable(); ok {
		header, _ := m.maskLabels()
		if m.revealed {
			return append(info, shortcut.HeaderInfo{Key: header, Value: fmt.Sprintf("revealed (%d)", m.masked), Style: theme.HeaderWarnValueStyle()})
		}
		return append(info, shortcut.HeaderInfo{Key: header, Value: fmt.Sprintf("masked (%d)", m.masked), Style: theme.HeaderValueStyle})
	}
	return info
}

// lineCount says how many lines are showing, and out of how many when a filter
// is narrowing them. A bare count under an active filter would read as the size
// of the document, which is the one thing it is not.
func (m Model) lineCount() string {
	total := m.shownLines()
	if m.matchedLines == total {
		return fmt.Sprintf("%d", total)
	}
	return fmt.Sprintf("%d/%d", m.matchedLines, total)
}

// GetShortcuts is state-aware (Rule 130): every key that depends on the kind of
// document or on what its source can do is offered only when it would work.
func (m Model) GetShortcuts() shortcut.Shortcuts {
	if !m.hasDocument() {
		return []shortcut.Shortcut{{Key: "esc", Description: "Go back"}}
	}

	var shortcuts []shortcut.Shortcut

	if m.structured() {
		// ←→ collapses a node, which only the tree has — greyed in the text
		// pane rather than dropped, for the same reason as w and / below.
		inTree := m.display == displayTree
		display := "Show as tree"
		if inTree {
			display = "Show as text"
		}
		shortcuts = append(shortcuts,
			shortcut.Shortcut{Key: "←→", Description: "Collapse/Expand", Disabled: !inTree},
			shortcut.Shortcut{Key: "f", Description: display},
		)
	}

	// The same key, and the wording says which way it goes — "Show raw" on a
	// rendered document, "Show rendered" on its source.
	if m.renderable() {
		if m.display == displayRendered {
			shortcuts = append(shortcuts, shortcut.Shortcut{Key: "f", Description: "Show raw markdown"})
		} else {
			shortcuts = append(shortcuts, shortcut.Shortcut{Key: "f", Description: "Show rendered markdown"})
		}
	}

	// The tree is the same document seen another way, and `f` toggles between
	// the two — so the text pane's keys are greyed there rather than dropped
	// (Rule 130). Hiding them made three entries appear and disappear on every
	// press of a key whose whole job is to switch back and forth.
	//
	// What depends on the *document* rather than on the display stays out of
	// the list entirely: a Markdown file has no verbosity and never will, which
	// is a different screen's worth of difference, not a "not now".
	inTree := m.display == displayTree
	// In two columns a line is cut, its numbers are the file's and always shown, and the jump counts the
	// lines of one column: the three keys stay, greyed, with their reason said when pressed (Rule 130).
	inSplit := m.split()
	shortcuts = append(shortcuts, shortcut.Shortcut{Key: "w", Description: "Toggle wrap", Disabled: inTree || inSplit})
	if m.isDiff() {
		shortcuts = append(shortcuts, shortcut.Shortcut{Key: "←/→", Description: "Scroll sideways", Disabled: !m.sideKey().Enabled()})
		// The wording says which way the key goes.
		description := "Show in two columns"
		if inSplit {
			description = "Show in one column"
		}
		shortcuts = append(shortcuts, shortcut.Shortcut{Key: "d", Description: description, Disabled: !m.layoutKey().Enabled()})
		// Every diff has `a`, greyed where the source cannot read the file whole (Rule 130).
		description = "Show the whole file"
		if src, ok := m.wholeable(); ok && src.WholeFile() {
			description = "Show the changed lines only"
		}
		shortcuts = append(shortcuts, shortcut.Shortcut{Key: "a", Description: description, Disabled: !m.wholeKey().Enabled()})
	}
	if m.isLog() {
		shortcuts = append(shortcuts, shortcut.Shortcut{Key: "v", Description: "Verbosity", Disabled: inTree})
	}
	shortcuts = append(shortcuts,
		shortcut.Shortcut{Key: "/", Description: "Search", Disabled: inTree},
		// Beside the search it modifies, and greyed with it: the case is a
		// property of the `/` filter, and a document has one whether or not a
		// query is running — so it is offered before one is typed, the way `w`
		// is offered before there is anything to wrap.
		shortcut.Shortcut{Key: "s", Description: "Toggle case", Disabled: inTree},
		// The gutter and the jump belong to the text pane for the same reason as
		// the wrap: the tree has rows, not lines, and a line number there would
		// name nothing.
		shortcut.Shortcut{Key: "n", Description: "Toggle line numbers", Disabled: inTree || inSplit},
		shortcut.Shortcut{Key: "g", Description: "Go to line", Disabled: inTree || inSplit},
	)

	shortcuts = append(shortcuts, shortcut.Shortcut{Key: "c", Description: "Toggle coloring"})

	// The wording says which way the key goes. Not greyed in the tree: the
	// values are hidden there too.
	if _, ok := m.maskable(); ok {
		if m.revealed {
			shortcuts = append(shortcuts, shortcut.Shortcut{Key: "m", Description: "Mask values"})
		} else {
			shortcuts = append(shortcuts, shortcut.Shortcut{Key: "m", Description: "Reveal values"})
		}
	}

	shortcuts = append(shortcuts, shortcut.Shortcut{Key: keymap.Copy, Description: "Copy content to the clipboard"})
	if _, ok := m.pathed(); ok {
		shortcuts = append(shortcuts, shortcut.Shortcut{Key: keymap.IDE, Description: "Open in the configured IDE"})
	}

	if _, ok := m.timestamps(); ok {
		shortcuts = append(shortcuts, shortcut.Shortcut{Key: "t", Description: "Toggle timestamps"})
	}
	if m.source != nil {
		shortcuts = append(shortcuts, shortcut.Shortcut{Key: "ctrl+r", Description: "Reload"})
	}
	if _, ok := m.followable(); ok {
		// The wording says which way the key goes, the way `f` does above.
		if m.following {
			shortcuts = append(shortcuts, shortcut.Shortcut{Key: keymap.Fetch, Description: "Stop following"})
		} else {
			shortcuts = append(shortcuts, shortcut.Shortcut{Key: keymap.Fetch, Description: "Follow live output"})
		}
	}
	if _, ok := m.pageable(); ok {
		shortcuts = append(shortcuts, shortcut.Shortcut{Key: keymap.Pager, Description: "Open in system pager"})
	}

	return append(shortcuts,
		shortcut.Shortcut{Key: "esc", Description: "Go back"},
		shortcut.Shortcut{Key: "?", Description: "Help"},
	)
}

// GetHelpContent implements help.Provider (Rule 114).
func (m Model) GetHelpContent() help.Content {
	return help.Content{
		Title: "Viewer",
		Description: "A read-only view of one document. JSON and XML open on a navigable tree; " +
			"Markdown opens rendered, with its markers applied rather than shown; " +
			"YAML, TOML, Dockerfiles and shell scripts open as colored text; " +
			"logs open as text with a verbosity filter; everything else opens as text. " +
			"The viewer is opened from another view — a file in workspaces, an inspect or a log in containers, a diff in the git view — and Esc returns there.",
		KeyBindings: []help.KeyBinding{
			{Key: "↑", Description: "Move up"},
			{Key: "↓", Description: "Move down"},
			{Key: "→", Description: "Expand the selected node (tree)"},
			{Key: "←", Description: "Collapse the selected node (tree)"},
			{Key: "←/→", Description: "Scroll sideways by 8 columns (diff, with wrap off)"},
			{Key: "shift+←/→", Description: "Scroll sideways by half the width of the text (diff, with wrap off)"},
			{Key: "f", Description: "Switch between the derived view — tree, or rendered Markdown — and the source"},
			{Key: "c", Description: "Turn syntax coloring on or off"},
			{Key: "m", Description: "Mask or reveal the environment values of a container inspect — Config.Env and Config.CreateCommand (masked when it opens)" +
				"; in the inspect of an image, Config.Env, ContainerConfig.Env and the build instructions it repeats"},
			{Key: keymap.Copy, Description: "Copy the document's content to the clipboard"},
			{Key: keymap.IDE, Description: "Open the file in the configured IDE (files only)"},
			{Key: "w", Description: "Soft-wrap long lines (text)"},
			{Key: "v", Description: "Cycle the minimum log level shown (logs)"},
			{Key: "/", Description: "Search the text — matching lines only, occurrences highlighted"},
			{Key: "s", Description: "Search with the case, or without it (text)"},
			{Key: "n", Description: "Show or hide line numbers (text)"},
			{Key: "g", Description: "Go to a line by its number (text)"},
			{Key: "t", Description: "Show or hide timestamps (container logs)"},
			{Key: "ctrl+r", Description: "Reload from the source"},
			{Key: keymap.Fetch, Description: "Follow live output — re-reads the log every 2s in this pane, and keeps the view pinned to the bottom. Press F again to stop (container logs)"},
			{Key: keymap.Pager, Description: "Open in the system pager, which streams rather than polls. Leave it with 'q' (container logs)"},
			{Key: "esc", Description: "Return to the view the document was opened from"},
			{Key: "?", Description: "Show this help"},
		},
		Sections: []help.Section{
			{
				Title: "The source, and the view derived from it",
				Body: "f switches between the document as it is on disk and the one view its kind derives from it. " +
					"A JSON or XML document derives a tree: → expands a node, ← collapses it, and a closed container " +
					"shows how many children it holds. A Markdown document derives its rendered form: the #, the ** " +
					"and the backticks are applied as weight, italics and color instead of being shown, list bullets " +
					"become •, a quote becomes a rule down the margin, and a fenced code block keeps the coloring of " +
					"its own language. Press f again for the source, to the character. " +
					"A kind derives at most one view, so f is never ambiguous — and for a kind that derives none it " +
					"is hidden rather than offered and ignored: that covers logs, YAML, TOML, Dockerfiles and shell " +
					"scripts, all of which are colored but not walkable.",
			},
			{
				Title: "What rendering does not do",
				Body: "Links, tables and horizontal rules are shown as they are written. A link's brackets are " +
					"ordinary text to the lexer, indistinguishable from a bracket in a sentence, and this viewer " +
					"guesses at nothing — the link text and its URL are colored apart instead. Nothing is out of " +
					"reach either way: f shows the source exactly.",
			},
			{
				Title: "Coloring",
				Body: "c turns syntax coloring on and off, in the tree and in the text alike. JSON, XML, YAML, TOML, " +
					"Markdown, Dockerfiles and shell scripts are colored. A file is recognized by its extension or by " +
					"its whole name — Dockerfile, Dockerfile.dev, .bashrc — and never by what its content looks like; " +
					"the one exception is a file with no extension at all opening on a shebang, which is the file " +
					"naming its own interpreter. With coloring off the document reads as plain text, and a rendered " +
					"Markdown keeps its markers hidden: c is coloring, f is the display. Colors follow the current " +
					"theme; no document has colors of its own.",
			},
			{
				Title: "Search",
				Body: "/ searches the text. Lines with no match are hidden and the header counts what is left, so " +
					"a search reads as a filter — and every occurrence in the lines that remain is highlighted, which " +
					"is what says where the match is in a long line. The highlight is not syntax coloring: it stays " +
					"on with c off, it survives soft wrap, and in a log the line keeps its level color around it. " +
					"s decides whether the case counts. It is off by default, so ERROR and error are the same " +
					"search; turn it on and the bar shows Aa. It applies to the search already running, without " +
					"retyping it, which is what makes the two readings comparable.",
			},
			{
				Title: "Line numbers, and going to one",
				Body: "n shows the line numbers, in a gutter down the left. They are the document's own numbers " +
					"and not a count of what is on screen: under a search or a verbosity filter they stay as they " +
					"are, with gaps where the hidden lines were — which is the only reading that lets a line be " +
					"quoted by its number. A soft-wrapped line numbers its first row and leaves the rest blank, " +
					"because a number says where a line begins. " +
					"g asks for a number and goes there, putting that line at the top of the pane. A number past " +
					"the end of the document is refused, and so is one the filter is hiding: it says which, and " +
					"nothing moves — jumping somewhere else while showing a number that is not the one you asked " +
					"for would be worse than not jumping at all.",
			},
			{
				Title: "Log verbosity",
				Body: "v cycles the minimum level shown: all, trace, debug, info, warn, error. A line with no level " +
					"of its own inherits the level of the line above it, so a stack trace stays with the error that " +
					"raised it — filtering to 'warn and above' never breaks one apart. A line before any level at all " +
					"is always shown.",
			},
			{
				Title: "Reload and follow",
				Body: "ctrl+r re-reads the document from where it came from — the file on disk, or docker. For " +
					"container logs, F follows live output inside the panel (it suspends nothing) and V opens the " +
					"system pager, which suspends the TUI (leave it with q); the document is re-read on the way back.",
			},
			{
				Title: "Masked values",
				Body: "A container inspect opens with the values of its sensitive environment variables " +
					"(Config.Env, and under Podman the -e and --env options of Config.CreateCommand, which repeat " +
					"them) hidden behind ********, a mask of the same length whatever the secret's. A " +
					"variable is sensitive when its name contains TOKEN, SECRET, PASSWORD, KEY, CREDENTIAL or PROXY, or " +
					"matches a pattern of containers.sensitive_env; KEYBOARD_LAYOUT and NO_PROXY are hidden too, on purpose. " +
					"The footer says how many were hidden for a few seconds, and the header keeps the state and the count. The rule is by name only, so masking can miss secrets: " +
					"a secret under an ordinary name is shown, and so are the command and the labels. m reveals " +
					"the values and the header says Env revealed; m again hides them and drops the search, which " +
					"may hold what was just hidden. What is shown is what a " +
					"search looks through and what Y copies. Reload keeps the state; closing the inspect and " +
					"opening it again starts masked, and nothing is saved.\n" +
					"The inspect of an image (opened from the Layers level of the Images tab) is masked the same way: " +
					"Config.Env and ContainerConfig.Env, and the values assigned by the build instructions the document " +
					"repeats (History created_by, ContainerConfig.Cmd, Config.OnBuild). Its labels, Config.Cmd and " +
					"Config.Entrypoint are shown as they are.\n\n" +
					"A volume inspect hides the values of its Options in the same way: the sensitive entries of Options " +
					"(a key such as password) and the sensitive name=value pieces of the mount options a CIFS volume " +
					"carries (username=u,password=...), by name only, so a password under another name, or inside device, is shown, " +
					"and so are the labels. The header says Options instead of Env.",
			},
			{
				Title: "Copying and editing",
				Body: "Y copies the document's own text to the clipboard — the source, not what f currently " +
					"renders, so a rendered Markdown still copies its markers. O hands the file to the configured " +
					"IDE (app.ide_command); it only appears for a document backed by a real file on disk, so an " +
					"inspect or a container log does not offer it.",
			},
			{
				Title: "Diffs",
				Body: "A diff opened from the git view, or from the Remediation tab of :sec, is colored by what a line is: added lines, removed lines, the @@ line of each hunk and the header of each file. " +
					"c turns the coloring off. The footer says what the reading did not show whole: that an external diff program and textconv filters are never run, " +
					"so the diff is the one of the raw content, whatever the repository configures; that the diff stops where it was cut, at 1 MiB or at 20000 lines; or that it holds nothing. " +
					"The technical header of a single file is hidden: the footer says New file, Deleted file or the change of mode, and a row says it where nothing else is left. " +
					"In a diff of several files each header is one separator with the path and what happened to the file, a long path losing its start. " +
					"Line numbers, g and the Lines count of the header count the lines shown, not the hidden ones or the separators; / does not search them and Y still copies them. " +
					"A header the viewer does not recognize is shown as git wrote it. " +
					"What a repository holds is shown and never acted on: an escape sequence, a bidirectional mark or any other control character is drawn as text (an escape as ␛, " +
					"a mark as <U+202E>) and a carriage return, which says a line ends in CRLF, as ␍. Y copies the text as it is shown here, and ctrl+r reads the diff again, keeping the line at the top of the pane when the new text still has it. " +
					"Esc stops a read that has not finished and goes back to the view the diff was opened from, on the same row.",
			},
			{
				Title: "Diffs in two columns",
				Body: "From 120 columns a diff opens in two columns: the old text on the left, the new text on the right, each line with its number in the file. " +
					"A removed line faces the added line that replaces it, and a line with no counterpart faces a hatched cell. Every line carries a - or a + as well as its color, " +
					"and inside a modified line the characters that changed are marked more strongly. A line wider than its column is cut with …, and a tab advances to the next multiple of four cells. " +
					"d switches between the two layouts and the choice lasts until the viewer is closed; below 80 columns two columns are not offered. " +
					"In two columns w, n and g are not available: lines are cut, the numbers are always shown and are the file's own. " +
					"/ and s search the unified text, so + and - are part of what is searched: the rows with a match stay and each occurrence is highlighted. " +
					"Y copies the unified text, not the columns.",
			},
			{
				Title: "Scrolling a diff sideways",
				Body: "With wrap off, ← and → move the text of a diff by 8 columns and with shift by half its width, in one column and in two, where both columns move together. " +
					"The line numbers and the - or + sign stay in place, and … marks each side where a line continues. The footer says which columns are shown. " +
					"A line is read up to 10000 cells, and the footer says when one was cut there. / and Y still read the whole text.",
			},
			{
				Title: "Diffs of the whole file",
				Body: "The diff of one file opens with every line of the file, the unchanged ones among the added and removed ones, so the change is read where it sits; the view scrolls to the first changed line. " +
					"The diff of a commit, or of all the files of one, opens with the changed lines and a few lines around them, since every file whole would fill the cap. " +
					"a switches a diff between the two, in one column and in two, and reads it again from the repository: the key waits while a read runs. It is greyed on a diff that was not read from a repository, such as the Remediation diff. " +
					"A file longer than the cap is cut where the diff is cut, and the footer says so, and that the changes may be below the cut; reading the changed lines only with a shows them. " +
					"A binary file says it is binary and a submodule shows the commit it points at, whole file or not.",
			},
			{
				Title: "What will not open",
				Body: "A file over 5 MB is refused, and so is a binary one: the footer says which. A malformed JSON " +
					"or XML is not refused — it opens as text, with a note saying it would not parse, because it is " +
					"exactly the file you need to look at.",
			},
		},
	}
}
