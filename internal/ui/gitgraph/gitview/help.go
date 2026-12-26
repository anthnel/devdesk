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
		Description: "The history, the changes, the branches and the stash of one repository, read-only apart from space, which stages and unstages files, F, Z, the switch of a branch, the tracking of a remote branch, N, which makes a branch or, at the Changes level, commits what is staged or, at the Stash level, stashes the changes, enter at the Stash level, which applies and drops an entry, and D and P, which delete merged ones: " +
			"the view reads the repository when it is opened and when you ask, never on a timer, and starts no program the repository names. " +
			"space on a changed file stages it or, on a staged one, unstages it, and space on All changes stages every change listed; Enter on a commit lists the files it changed, and enter on a file or on a changed file shows its diff in the viewer; F fetches the remote of the upstream and fast-forwards the branch; Z pushes the branch to its upstream and nothing else; enter on a local branch of the Branches level switches to it and enter on a remote branch tracks it; N makes a branch at a commit; D on a local branch deletes it when it is merged; enter on a stash entry DevDesk made applies it and then drops it, after a confirmation; D on a stash entry DevDesk made drops it after a confirmation; P on the Branches level deletes the merged local branches in one go; N at the Stash level stashes the staged, unstaged and untracked files in one entry after a confirmation; the keys of the other actions are in the header, greyed, until the actions are delivered.",
		KeyBindings: gitgraph.HelpBindings(m.level),
		Sections: []help.Section{
			{
				Title: "Levels",
				Body: "Graph lists the commits, newest first, Changes the files of the working tree, Branches the local and remote branches and the tags, " +
					"and Stash the stash entries. Press tab to go to the next level and shift+tab to the previous one; esc goes back to the workspaces list on the same repository, " +
					"or from the files of a commit back to the commits.",
			},
			{
				Title: "Commits",
				Body: "Graph lists the commits of every local branch, remote branch and tag, newest first: the short hash, the references that end at the commit, the subject, the author and how long ago. " +
					"The references read 'HEAD -> main' for the branch that is checked out, then the other branches, the remote branches and the tags, written 'tag: v1.0'; " +
					"when they do not all fit, '+2' says how many are left out. The filter matches the hash, the subject, the author and every reference name, hidden ones included. " +
					"The Graph column draws the lanes that join each commit to its parents: a dot for the commit, a vertical stroke for a branch that goes on, and a stroke that leaves the commit sideways for a merge or a fork. " +
					"A lane keeps its colour from the commit that opens it to the one that ends it, and the shapes show the structure without colour. " +
					"With more lanes than the window has room for, or more than ten, the last ones are grouped into a single '…' so the other columns keep their place; " +
					"on a terminal that draws ambiguous-width characters on two cells (an East Asian locale) the lanes are drawn with * | / \\ - + instead. " +
					"The first " + strconv.Itoa(gitread.PageSize) + " commits are listed; when the history goes on, the next " + strconv.Itoa(gitread.PageSize) + " are read as the cursor reaches the last row, up to " + strconv.Itoa(gitread.MaxCommits) + " in all, and the footer says 'End of history' when there is no more. " +
					"The filter only covers the commits loaded so far, so no page is read while it is on. If a branch moves between two pages, the list is read again from the start.",
			},
			{
				Title: "Branches",
				Body: "Branches lists the local branches, then the remote branches, then the tags, each with the short hash of the commit it points at; Type says which. " +
					"A star marks the branch that is checked out. For a local branch, Upstream is the branch it tracks and Tracking is ⇡n commits ahead and ⇣m behind it, or 'gone' when the upstream was deleted. " +
					"A remote branch that no local branch tracks and that no local branch is named after says 'no local equivalent'; the filter finds them by those words. " +
					"A tag shows the commit it ends at, an annotated tag being followed to its commit, and nothing here creates, deletes or moves a tag. " +
					"The names are drawn as plain text, whatever they hold. When the repository has more than " + strconv.Itoa(gitread.MaxRefs) + " references of a kind, the footer says how many are not shown.",
			},
			{
				Title: "Files of a commit",
				Body: "On the Graph level enter lists the files the selected commit changed against its first parent (a merge against its first parent, the first commit against nothing), in a table of its own: " +
					"each file says whether it was added, modified, deleted, renamed (with the old and the new name), copied or had its type changed. The first row, All files, is where the cursor starts: enter on it shows the diff of the whole commit, " +
					"and enter on a file shows the diff of that file only. esc goes back to the commits on the same commit; tab closes the list and goes to the next level. " +
					"Lines added and removed are not counted: git reads every file of the commit for that, which makes a very large commit slow to list. " +
					"A commit that changed no file lists only All files, whose diff says there are no differences. A copy opens the diff of a file that is wholly added. Renames and copies are looked for among at most 400 files on each side. " +
					"A commit that changed more than " + strconv.Itoa(gitread.MaxCommitFiles) + " files lists the first " + strconv.Itoa(gitread.MaxCommitFiles) + " and says how many are not shown; All files still shows them all. " +
					"The list is read when you press enter and never when the view opens. The names are drawn as plain text, whatever they hold.",
			},
			{
				Title: "Diffs",
				Body: "On the files of a commit enter shows what the commit changed, in one file or in all; on the Changes level it shows what a file changed in the working tree or, for a staged file, in the index. " +
					"The diff opens in the viewer, which colors it, scrolls it and searches it; esc there comes back to the same list and the same row, and reads nothing again. " +
					"An untracked file has nothing to compare with, so enter is greyed on it. " +
					"A diff is always the one of the raw content: an external diff program, a diff driver and a textconv filter that the repository names are never run, and the viewer says so. " +
					"A binary file reads 'Binary files ... differ', a submodule shows the commit it points at, and a diff over 1 MiB or 20000 lines is cut, with the number of lines it stops at. " +
					"What a repository holds is shown as text and never acted on: escape sequences and other control characters are drawn as ␛ or <U+202E>, a carriage return as ␍. " +
					"A path that starts with a dash or looks like a glob or a pathspec is a file name, and only that file is shown. " +
					"On a partial clone that would download an object to show a diff, enter is greyed and says so.",
			},
			{
				Title: "Staging",
				Body: "space on a changed file of the Changes level stages it: it goes into the index, and the same key on its Staged row unstages it. Nothing a file holds is ever touched, only whether the next commit will contain it. " +
					"The first row, All changes, counts the files a stage of everything would stage, and space on it asks first ('Stage 12 files?', with Cancel focused: ←→ chooses Stage or Cancel, enter answers, esc cancels, and no letter does), then stages exactly those files in one command. " +
					"An ignored file is never forced in, anywhere, and a file git has not got a commit for yet is unstaged by taking it out of the index. " +
					"A folder that is not tracked is one row and is staged as it is: everything in it that is not ignored goes in; a folder that is a repository of its own goes in as one entry, and the footer says so in warning colour. " +
					"A deleted file is staged as a deletion. A renamed file is unstaged under both of its names, so the rename comes back as it was. " +
					"A file staged and changed again is listed twice: staging its Unstaged row replaces the version that was staged with the one on disk, and unstaging its Staged row drops the version staged in between, with no question: the file on disk is as it was. " +
					"space is greyed on a conflict (resolve it in an editor first: staging it would mark it resolved), on a submodule whose folder is missing, on a staged file changed since on a branch with no commit, on All changes when there is nothing to stage, and when the status is not whole (more files than the level lists), where stage them from a terminal. " +
					"A repository whose own configuration declares a clean filter refuses every write, and when a file asked for goes through that filter the footer says so: staging would run it. A filter of your own (git lfs, a formatter) runs as it does for git add. " +
					"When git converts line endings (core.autocrlf) the footer says so in warning colour; core.safecrlf refuses the file and nothing is staged. The key waits for another git process: a lock on the index is refused with the file's name, and nothing is waited for.",
			},
			{
				Title: "Fetching and fast-forwarding",
				Body: "F fetches and fast-forwards like F in the workspaces list, with the same code, but it asks more first (see below). It fetches the remote of the branch's upstream, then moves the branch to the upstream's commit only if that is a fast-forward: " +
					"no merge commit, no rebase, no stash, and never a pull, whatever pull.rebase, pull.ff or the branch's own settings say. The footer says 'Fetching origin...' while it runs, then " +
					"'Fast-forwarded main: 3 commits' or 'Fetched origin: already up to date', and the graph and the counts are read again. " +
					"It is greyed, with its reason in the footer when you press it and with nothing fetched, when the working tree has changes (staged, unstaged or untracked: the footer names a few files) and when the branch has diverged from its upstream, even when nothing is behind. " +
					"The divergence is read from the remote branches the view shows, which are as old as the last fetch: after a force-push upstream a branch can look diverged until something fetches, and F of the workspaces list fetches first. " +
					"It is also greyed with no upstream, on a detached HEAD, in a bare repository, when the upstream is a local branch, when its remote name is not valid or its remote could not be read, when the upstream is not tracked under its remote's own name (refs/remotes/<remote>/), and where Git writes are not available. " +
					"It writes its branches only under refs/remotes/<remote>/ and moves no tag: whatever remote.<name>.fetch says, another local branch and a local tag keep their values, a tag the remote moved keeps its value here, and the remote-tracking branch of a branch the remote deleted stays. Tags that are new and that point into what was fetched are created, as git brings them, and none that exists is moved; a remote you do not trust can still create a tag named like a local branch of yours. Two remotes whose names nest (one called a/b and one called a) can write the same remote branch, which then changes at each fetch: that is git's default. " +
					"A repository that fetches every tag (tagOpt = --tags) whose remote moved a tag makes git refuse the fetch: F fails, the branch is not moved and the remote branches are updated. " +
					"A failure of the network, of the authentication or of the time limit is named, and the branch is not moved. esc stops it before the fast-forward starts; once it has started it finishes, so the working tree is never half updated, and the footer says 'Done before the cancellation arrived'. " +
					"It uses your own credential helper or ssh agent, and the forge token of DevDesk for a remote of the forge over https, as F in the workspaces list does: the token is not sent when the repository's own configuration rewrites or redirects the remote, and the footer then starts with 'Fetched without the forge token (check logs)'.",
			},
			{
				Title: "Pushing",
				Body: "Z pushes the current branch to its upstream, after a confirmation that names how many commits are sent, where, and the subject of the last one: ←→ chooses Push or Cancel (Cancel has the focus) and enter answers. " +
					"The push is one explicit reference, the branch to the reference its upstream names on the remote, and nothing else: never forced, no branch is deleted, no other branch and no tag is sent, " +
					"whatever remote.<name>.push, push.default, push.followTags, push.recurseSubmodules, push.gpgSign, remote.<name>.mirror or a push option say. " +
					"No hook of the repository runs: pre-push and reference-transaction are never started by DevDesk, and the confirmation says so for each the repository has ('This repository's pre-push hook does not run from DevDesk'); if your tests run before a push, run them in a terminal. " +
					"When the remote has commits the branch lacks the server refuses and the footer says 'press F first'; a branch that has diverged is refused with nothing sent, and F refuses it too, so merge or rebase it in a terminal. " +
					"Z is greyed with no upstream or a gone one (creating one is not supported yet), on a detached HEAD, in a bare repository, with nothing to send, on a diverged branch, when the branch pushes to another remote than its upstream's (branch.<name>.pushRemote or remote.pushDefault), " +
					"when the upstream is a local branch or is not tracked under its remote's own name, and where Git writes are not available. " +
					"A repository that routes files to Git LFS is not pushed from here, with nothing sent, because DevDesk does not run the hook that uploads the objects: Z is greyed with that reason once DevDesk has read it: the first press reads it once (esc stops it) and says the refusal, or opens the confirmation; ctrl+r forgets it, and a push is refused the same whenever the repository turns out to use LFS. " +
					"It is also refused, with nothing sent, when the remote is a folder on this machine (the repository it names would run its own hooks here: push it in a terminal), a mirror, not configured or not an http, https, ssh or git address. " +
					"A failure of the network, of the authentication or of the time limit is named, and says whether anything was sent; esc stops the push and says it may have reached the remote, which F checks. " +
					"The remote branches the counts come from are as old as the last fetch: the server decides whether the push is a fast-forward.",
			},
			{
				Title: "Tracking a remote branch",
				Body: "Enter on a remote branch of the Branches level makes the local branch of the same name without the remote's prefix (origin/feat becomes feat), at the commit the row shows, sets its upstream to that remote branch, then switches to it under the rules of switching. " +
					"The remote is never guessed: DevDesk reads the refspecs of every remote when you press enter and again right before it writes, and refuses unless exactly one remote can be meant (for example when two remotes fetch into the same references, none does, or the remote excludes the branch from its fetch). " +
					"It is greyed on origin/HEAD, which only points at another remote branch, and when a local branch of that name already exists: the footer says 'Local branch <name> already exists', and nothing is switched to it for you. " +
					"On a clean working tree on a branch it starts at once and the footer says 'Created <branch> tracking <remote>/<branch> and switched to it'; with changes in the working tree, or from a detached HEAD, the question of a switch is asked first, with the title 'Track <remote>/<branch> and switch to it?', which says the local branch it makes. " +
					"Nothing is fetched first, so the row is as old as the last fetch. Each step that fails leaves a state the footer names: nothing made, or the branch made with an upstream that is not the row's, or with none, and not switched ('Created <branch> — its upstream is not <remote>/<branch> — not switched: check logs'), or the branch made with its upstream and not switched. " +
					"Once git has started, the tracking cannot be stopped: esc says 'Switching can't be interrupted once started'. The user's branch.autoSetupRebase setting still applies to the new branch.",
			},
			{
				Title: "Switching branches",
				Body: "Enter on a local branch of the Branches level switches to it, never forced: DevDesk starts one command, 'git switch' with the name taken literally, so a branch called README or src is a branch and never a file, " +
					"and no option that discards, merges or stashes your changes exists. A remote-only branch is not guessed into a local one. On a clean working tree the switch starts at once and the footer says 'Switched to <branch>'. " +
					"With changes in the working tree DevDesk first reads which files the two branches differ on: if a changed file (staged, not staged or untracked) is one of them the switch is refused, with nothing changed, and the footer names a few files; " +
					"otherwise a confirmation says that your changes go with you, and git moves only HEAD. A detached HEAD asks only when commits are on no branch (no branch, tag, remote branch or stash carries them): it says how many and which commit HEAD is on, and to press N to keep them on a branch; when it could not tell, it says so and asks all the same. An ignored file that the other branch tracks is never replaced: DevDesk looks for one before it asks git, on a clean tree too, and the footer names a few files. " +
					"Enter is greyed on the current branch, on a branch checked out in another work tree (the footer says where), on a name DevDesk cannot give git literally (HEAD, -), during a merge, rebase, cherry-pick, revert or am, while the index holds conflicts, in a partial clone (files may be missing) and where Git writes are not available. " +
					"A repository with more changed files than the Changes level lists is refused too: the files cannot all be compared. A submodule the other branch replaces is refused when its folder holds files, because a status does not see what is inside a submodule and a switch deletes it; and so is a submodule left clean (nothing of it is read, so a clean one cannot be told from one with work in it). A branch whose attributes send the files it writes to Git LFS is refused where Git LFS is set up and git-lfs is missing, and with git-lfs the footer says the switch may download files; a branch that sends files to another filter program of this machine, or changes the Git LFS server (.lfsconfig) while sending files to it, is refused. The switch cannot be stopped once git has started it (the five-minute limit still applies): esc then says 'Switching can't be interrupted once started'; " +
					"Git can exit 0 for a switch it cut short (an 'error:' line, HEAD already moved): every 'error:' line of a switch is a failure, never a success, and the message names no count when no file is named. " +
					"The footer message says the cause: 'Cannot update <file>' for a file of the switch git could not write (a path too long for this system says so), and what git said is in the log. " +
					"The state the switch left is a line of its own above the message: 'Switch did not complete: HEAD is on <branch>, 2 files not updated', or '..., no file was changed' when HEAD stayed where it started. " +
					"That line is not a message and does not expire: it stays on every level while it is true, ctrl+r counts again, and it goes when the files are written, or when HEAD moves on or leaves the branch. " +
					"A count is only said when it can be counted: when the status cannot be read, or git said something DevDesk does not know, the message is 'HEAD is on <branch> — check logs' and no count is ever added to it. " +
					"A hook of the repository (post-checkout) does not run.",
			},
			{
				Title: "Deleting a branch",
				Body: "D on a local branch of the Branches level deletes it when it is merged, never forced: nothing here deletes a remote branch or a tag, and no option that forces exists. " +
					"DevDesk first reads what the branch holds that HEAD does not and how far it is from its upstream, with the footer saying 'Checking feat...' (esc ends the read). " +
					"A branch with commits HEAD does not hold, or with commits its upstream does not have, is refused with their number and nothing is asked; otherwise a confirmation names the commit the branch was on, with Cancel focused: enter answers, esc cancels, and no letter does. " +
					"It says what git cannot: that the branch was never pushed, or that its upstream is gone. Delete runs one command, git branch --delete, and the footer then says 'Deleted feat (was 1a2b3c4d)', with the key that makes a branch there again, on a line of its own that stays until another write or ctrl+r. " +
					"D is greyed on the current branch, on a branch another work tree has checked out (the footer says where), on a name DevDesk cannot give git literally, on a detached HEAD, during a merge, rebase, cherry-pick, revert or am, and where Git writes are not available. " +
					"What the confirmation showed is read again before git starts, and git itself refuses a branch it does not find merged. The deletion cannot be stopped once git has started: esc says so.",
			},
			{
				Title: "Pruning merged branches",
				Body: "P on the Branches level deletes, in one go, the local branches that HEAD already holds, never forced: nothing here deletes a remote branch or a tag, and no option that forces exists. " +
					"The key is lit on any row of the level: it acts on the repository. DevDesk first lists the merged branches, with the footer saying 'Looking for merged branches...' (esc ends the read); " +
					"with nothing to delete the footer says 'Nothing to prune', and how many branches were kept because they are not pushed. Otherwise a confirmation lists the first twenty names and how many more there are, " +
					"with Cancel focused: ←→ chooses Delete or Cancel, enter answers, esc cancels, and no letter does. " +
					"It keeps, and says how many: a branch that is not pushed (no upstream, or commits its upstream does not have), the current branch, a branch checked out in another work tree, " +
					"and every default branch: main, master, the branch the HEAD of each remote points at and any branch that tracks one; when a remote does not say where its HEAD points, develop, dev, trunk and release/* are kept too, and the confirmation says which remote. A branch whose upstream is gone is deleted, and the confirmation says how many. " +
					"At most 100 branches go in one P, in name order; the confirmation says how many are left for another P. " +
					"Each branch is read again right before its own deletion and goes only if it is still merged, still on the commit the confirmation named and not checked out elsewhere; one that is not is skipped and counted, and the others go on. " +
					"The footer then says one bilan, for example 'Deleted 3 branches', or 'Deleted 2 of 5 branches — 1 could not be deleted (checked out elsewhere), 1 skipped (tip moved), 1 already gone'. " +
					"A lock on one branch skips that branch; a lock on the repository itself stops the lot and says how many were not processed. " +
					"The tip of each deleted branch is written to the log, with its full hash, so a branch can be made again at it; the footer never says them. " +
					"A hook of the repository does not run. P is greyed on the other levels, on a detached HEAD, with no commit, during a merge, rebase, cherry-pick, revert or am, when the default branches cannot be read (too many remote branches), and where Git writes are not available. " +
					"The prune cannot be stopped once started: esc says so and the lot completes.",
			},
			{
				Title: "Committing",
				Body: "N on the Changes level commits what is staged, with a message of one line. A press reads the git identity once (user.name and user.email, or author.* and committer.*, from the configuration only: the environment variables of git and EMAIL do not count), " +
					"and the field opens with who the commit is by, where it goes (the branch and how many files are staged, or 'First commit on main', or the commit a detached HEAD is on) and how many changes stay as they are: only what is staged goes in, never an unstaged file. " +
					"enter commits and esc closes the field without committing; what was typed is kept as a draft until the view is closed, and N brings it back, also after a commit that did not happen. " +
					"A line break or a tab in a paste is a space, control characters and invisible ones are removed, and the message is taken as typed, with no prefix added. A message that is empty or longer than 1000 characters underlines the field and says why in the footer; a subject wider than 72 cells only gets a hint. " +
					"A detached HEAD asks first, after enter: the commit will belong to no branch, and Cancel has the focus (←→ chooses, enter answers, esc cancels, and no letter does). " +
					"The commit is one git command, never forced and never skipping a hook, and it can be stopped: esc stops the commit and its hooks, and HEAD says whether the commit was made (see Commit hooks). The footer says 'Committed 1a2b3c4 on main' and the view stays on the Changes level. " +
					"N is greyed with nothing staged, with unresolved conflicts, during a merge, rebase, cherry-pick, revert or am, in a bare repository and where Git writes are not available; the press says why without opening the field when the identity is not set, " +
					"when the repository's own configuration names a signing program (gpg.program, gpg.ssh.program, gpg.ssh.defaultKeyCommand...: DevDesk never runs a program a repository chose) " +
					"or when git cannot be asked which hooks a commit would start: those commits are made from a terminal. " +
					"The hooks of the repository run, and the field names them first (see Commit hooks). " +
					"A commit signs when your own configuration says so (commit.gpgSign, with your gpg.program or gpg.ssh.program), and the field says 'Signed with your GPG key' or 'your SSH key': the key agent must be unlocked before you press enter, because no terminal is attached and git cannot ask for a passphrase. " +
					"When the signature needs a passphrase the footer says so ('Signing needs a passphrase: unlock your key agent, or commit from a terminal'), nothing is committed and the message is kept; another failure names its reason ('Signing failed: no secret key — nothing was committed'). " +
					"What was learned stays until the next full read (ctrl+r).",
			},
			{
				Title: "Commit hooks",
				Body: "A commit runs the hooks git runs for a commit: pre-commit, prepare-commit-msg, commit-msg, post-commit, reference-transaction and post-index-change, and the hooks the configuration declares, " +
					"from the folder git would use (core.hooksPath, else the hooks folder of the repository). Nothing is skipped: there is no way to commit without them here. " +
					"The field announces them by name before anything runs ('This repository's hooks will run: pre-commit, commit-msg'), and never shows what a hook contains. " +
					"A fingerprint of the hooks is taken when the field opens and compared again right before git starts: a hook added, replaced, made executable or edited since is not run, the commit is refused as 'repository changed', and your message is kept. " +
					"The fingerprint does not cover what a hook reads or starts itself (a script it calls, its configuration, node_modules). A hook that is not executable is skipped by git, and the field and the footer say so. " +
					"When a hook fails the footer says which one and its exit code ('pre-commit hook failed (exit 3) — nothing was committed'); when post-commit fails after the commit was made, it says so and the commit stays. " +
					"What the hooks did to your files is said on lines of their own: when the staged files changed, how many files of the working tree a hook modified, and how many files a hook added to the commit. " +
					"What a hook printed opens by itself in the viewer when a hook failed and this view is on screen, and esc there comes back here; V shows the output of the last commit whose hooks printed something, at any time, and is greyed until one did. " +
					"Otherwise the footer says 'V shows the hook output' until the next write. The output is never written to the log, and past 64 KiB its head and its tail are kept with '… truncated' between them. " +
					"A hook does not see exactly what it sees in a terminal: git speaks English (LC_ALL=C), network protocols are cut so a hook cannot fetch or clone, the credential helper of the repository is empty, no terminal is attached (so no askpass and no password prompt either), and no editor or pager starts; the signing program is the one of your own configuration. " +
					"esc stops the commit and its hooks: git and the hook with every process it started are ended (SIGTERM, then SIGKILL after 2 seconds), and the footer says 'Stopping the commit' until they are. " +
					"HEAD says whether the commit was made, never the stop: 'Commit stopped — nothing was committed', or 'Committed 1a2b3c4 on main — post-commit hook was stopped' when the commit existed before the stop arrived. A stop rolls nothing back: the footer says when a hook changed the staged files or the working tree, and a lock git left behind is named and never removed. " +
					"There is no time limit: a commit that runs past a minute turns its footer line to a warning ('Commit hooks still running — 1m04s · esc stops them') and goes on until you press esc. " +
					"A hook gets no terminal and no input (git gives it /dev/null as its input): one that opens the terminal fails, and the footer says 'Hook needs interaction: commit from a terminal — nothing was committed', or 'a hook needed a terminal' after a commit that was made all the same. Commit from a terminal for those hooks.",
			},
			{
				Title: "Stashing",
				Body: "N on the Stash level stashes the staged, unstaged and untracked files in one entry, after a confirmation that lists them. An ignored file is never taken, and nothing is kept in the index. " +
					"The message of the entry is 'devdesk', the date and time in UTC, and the branch (the short commit on a detached HEAD), and the footer says 'Stashed 3 files — 1a2b3c4' with the first seven digits of the SHA of the entry. " +
					"DevDesk recognizes the entry by that SHA and by nothing else: it records the SHA, the branch and the work tree it was made in, only once it has checked that the entry git made is the one it asked for (its SHA is not the one the stack had before and its message is ours). " +
					"When another process pushes its own entry at the same moment, or the entry cannot be read or recorded, the entry still exists and holds every file, and the footer says the files are stashed but the entry is not recorded as one DevDesk made: the view treats it as foreign. " +
					"N is greyed with 'Nothing to stash' when the Changes level lists no staged, unstaged or untracked file, in a bare repository, with no commit and where Git writes are not available; " +
					"a tree that became clean before git started says nothing was stashed. When the stash fails the footer says whether your files are unchanged; when it does not, look at the files and at the stash list, since no file is deleted without an entry that holds it. " +
					"Once git has started, the stash cannot be stopped: esc says so. No hook of the repository runs.",
			},
			{
				Title: "Applying a stash entry",
				Body: "Enter on an entry of the Stash level that DevDesk made applies it, then drops it only when the apply succeeded, after a confirmation that names its message, date, branch, work tree and full SHA, with Cancel focused. " +
					"It says when the entry will be applied in another work tree or on another branch than the one it was made on. Staged changes come back unstaged and new files stay staged. " +
					"Enter is greyed when the working tree has local changes (untracked files included, ignored files not), during a merge or a rebase, on an entry DevDesk did not make, in a bare repository, with no commit and where Git writes are not available. " +
					"An ignored file standing where the entry would write refuses it before git runs, and the file is left as it is. " +
					"Conflicts are not predicted: when the apply stops on them the footer names the files, the changes that did apply stay, and the entry is kept. No other failure drops the entry either. " +
					"The footer then keeps 'Dropped stash entry <SHA>'. Once git has started, it cannot be stopped: esc says so.",
			},
			{
				Title: "Dropping a stash entry",
				Body: "D on an entry of the Stash level that DevDesk made drops it, after a confirmation that shows its message, date, branch, work tree and full SHA, with Cancel focused. An entry DevDesk did not make is read-only: D is greyed with 'Not created by DevDesk', and with its own reason when DevDesk's record cannot be read. " +
					"The entry is found by its SHA right before git runs, so an entry pushed meanwhile does not change which one goes; if it is gone, the footer says it no longer exists and nothing is run. " +
					"The footer then keeps 'Dropped stash entry <SHA>': git stash store <SHA> puts the entry back as long as git has not cleaned the commit up. " +
					"Another work tree that pushes or drops an entry at the very same moment can make git drop another one: the footer says so and names its SHA. Once git has started, the drop cannot be stopped: esc says so.",
			},
			{
				Title: "Creating a branch",
				Body: "N on the Graph level makes a branch at the selected commit (at the commit whose files are listed, while they are), and N on the Branches level at the commit HEAD is on. " +
					"A form opens: type the name, press enter to reach the buttons, ←→ choose Create, Create and switch or Cancel, and enter answers; esc cancels from anywhere and nothing is made. " +
					"The name is judged as you type, then by git: a name git refuses, one that starts with a dash, or one that exists or sits in the way of a branch (a/b next to a) is said in the footer and the field is underlined. " +
					"Create runs one command, git branch --no-track at the full hash, never forced and with no upstream set, and the footer says 'Created feat at 1a2b3c4d'. " +
					"Create and switch runs the checks of a switch first, so a switch that would be refused makes nothing, and then switches: with changes in the working tree, or from a detached HEAD, the questions of a switch are asked. " +
					"A name that was refused comes back in the form the next time you press N. N is greyed with no commit, with no commit selected and where Git writes are not available; Create and switch is greyed like a switch is. " +
					"Once git has started, the creation cannot be stopped: esc says so.",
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
