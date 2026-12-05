package gitview

import (
	"strings"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// status is the derived line of the footer, with no timer (Rule 128). In this order: the load of
// an empty table (the dot, never a body: Rule 139), why the repository cannot be read, why the
// level could not be read, what stops git from being used at all (a git that is absent, too old or
// whose version cannot be read), what the repository is, and a notice that blocks nothing. A message a key posted takes precedence over all of it, and
// expires.
func (m Model) status() components.Status {
	if m.reading() && m.activeRows(m.level) == 0 {
		return components.Status{Text: "Reading the repository...", Activity: true}
	}
	if m.repoFail != nil {
		return m.repoFail.Status()
	}
	if r := m.levelFail[levelIndex(m.level)]; r != nil {
		return r.Status()
	}
	verdict := gitgraph.Assess(m.entryFacts())
	if r, blocked := verdict.Refusal(); blocked {
		return r.Status()
	}
	if text, level := m.notes(); text != "" {
		return components.Status{Text: text, Level: level}
	}
	if r, ok := verdict.Notice(); ok {
		return r.Status()
	}
	return components.Status{}
}

// notes says what the repository is when it is not an ordinary one, and what the level does not
// show, joined in one line. The line is a Warn when HEAD is detached and an Info otherwise.
func (m Model) notes() (string, components.Level) {
	if !m.haveFacts {
		return "", components.LevelInfo
	}
	var out []string
	level := components.LevelInfo
	add := func(s string) {
		if s != "" {
			out = append(out, s)
		}
	}
	f := m.facts
	if f.State.Bare {
		add(noteBare)
	}
	if f.Head.Unborn && !f.State.Bare {
		if m.activeRows(keymap.GitGraph) == 0 {
			add(noteNoCommits)
		} else {
			add(noteBranchNone)
		}
	}
	if f.Head.Detached {
		level = components.LevelWarning
		add("HEAD detached at " + shortHash(f.Head.Commit))
	}
	if f.State.Shallow && m.level == keymap.GitGraph {
		add(noteShallow)
	}
	if f.State.Partial {
		add(notePartial)
	}
	if f.State.Linked {
		add(m.linkedNote())
	}
	add(m.levelNote())
	return strings.Join(out, " · "), level
}

// linkedNote says the work tree is a linked one and, when the list of the work trees could be
// read, of which repository.
func (m Model) linkedNote() string {
	if m.facts.Main == "" {
		return "Linked worktree"
	}
	return "Linked worktree of " + gitgraph.Subject(baseName(m.facts.Main))
}

// levelNote says what the table on screen does not hold.
func (m Model) levelNote() string {
	switch m.level {
	case keymap.GitChanges:
		return m.statusInfo.note()
	case keymap.GitBranches:
		return refsNote(m.refs)
	case keymap.GitStash:
		if m.stashTruncated {
			return "The list of stashes is cut short"
		}
		return ""
	}
	return m.page.note()
}

// WantsBlink reports whether the activity dot of the footer is on screen, so the router keeps
// its animation going (Rule 128).
func (m Model) WantsBlink() bool { return m.status().Activity }
