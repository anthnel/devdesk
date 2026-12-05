package gitview

import (
	"strconv"

	"github.com/anthnel/devdesk/internal/gitread"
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
				Title: "Commits",
				Body: "Graph lists the commits of every local branch, remote branch and tag, newest first: the short hash, the references that end at the commit, the subject, the author and how long ago. " +
					"The references read 'HEAD -> main' for the branch that is checked out, then the other branches, the remote branches and the tags, written 'tag: v1.0'; " +
					"when they do not all fit, '+2' says how many are left out. The filter matches the hash, the subject, the author and every reference name, hidden ones included. " +
					"The column called Graph is empty for now: the lanes that join the commits are not drawn yet. " +
					"The first " + strconv.Itoa(gitread.PageSize) + " commits are listed; when the history goes on, the footer says that older commits are not shown.",
			},
			{
				Title: "Status",
				Body: "The header names the branch, the upstream it tracks and how far the branch is from it: ⇡n commits ahead, ⇣n behind. " +
					"A detached HEAD says 'HEAD detached at <short hash>' in warning colour, and no branch is marked as the current one. " +
					"Changes lists every changed file with its state: a file changed in the index and in the working tree is listed twice, a rename shows the old and the new path, " +
					"a conflict says which side changed it, and a submodule is shown by the commit it points at. A list of more than " + strconv.Itoa(gitread.MaxFiles) + " files says how many more there are. " +
					"The repository is read when the view opens, on ctrl+r and when the terminal gets the focus back, never on a timer.",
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
