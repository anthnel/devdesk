package gitgraph

// Drawable makes a line a repository or git wrote safe to put in the footer: escape sequences
// are stripped, the control and bidirectional characters that remain are replaced, and the
// credentials of a URL are masked. It is the treatment a sentence of another package gets in a
// refusal, offered to the view for the words of a failure it shows (the first line of git's
// error), so that no view makes a second one.
func Drawable(s string) string { return sentence(s) }

// Subject is Drawable for a name (a branch, a remote, a folder): the same treatment, then a cut
// at a width that leaves room for the rest of the sentence.
func Subject(s string) string { return subject(s) }
