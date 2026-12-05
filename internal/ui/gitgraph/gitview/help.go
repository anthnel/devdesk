package gitview

import (
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/help"
)

// GetHelpContent is the help of the level on screen (Rule 114): the keys of the key table at
// this level and the cells where a key is greyed, from the table itself, then what the view
// reads and what it says about a repository that is not an ordinary one. It cites only the keys
// the level binds or greys (gitgraphtest.AssertHelp).
func (m Model) GetHelpContent() help.Content {
	return help.Content{
		Title: "Git",
		Description: "The history, the changes, the branches and the stash of one repository, read-only for now: " +
			"the view reads the repository when it is opened and when you ask, never on a timer, and starts no program the repository names. " +
			"The keys of the actions are in the header, greyed, until the actions are delivered.",
		KeyBindings: gitgraph.HelpBindings(m.level),
		Sections: []help.Section{
			{
				Title: "Levels",
				Body: "Graph lists the commits, newest first, Changes the files of the working tree, Branches the local and remote branches and the tags, " +
					"and Stash the stash entries. Press tab to go to the next level and shift+tab to the previous one; esc goes back to the workspaces list on the same repository.",
			},
			{
				Title: "Repositories that are not ordinary",
				Body: "An empty repository says that it has no commits yet, and still lists its untracked files. A shallow clone stops at its boundary, a partial clone never downloads a missing object, " +
					"a bare repository has no working tree and no Changes, and a linked worktree names the repository it hangs from. " +
					"A folder that git refuses because another user owns it is not opened, and DevDesk does not change git's safe directories.",
			},
			gitgraph.RefusalsHelpSection(),
		},
	}
}
