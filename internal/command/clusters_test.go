package command

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// OC-62 (DEVDESK-879), step 62a.4, criterion 1: `:clusters` and `:k8s` open the Clusters view; `:kind` is
// an unknown command (no alias `kind`, in the parser, the registry and the palette): the tool is never
// named by DevDesk (guard G10 reads this package).
//
// Needs, to compile: ViewClusters ViewType = "clusters" and the registry entry
// {Name: "clusters", Aliases: []string{"k8s"}, Description: "Local Kubernetes clusters and their nodes"}
// between agent-usage and configuration.

func TestClustersAndK8sOpenTheView(t *testing.T) {
	if ViewClusters != "clusters" {
		t.Errorf("ViewClusters = %q, want %q", ViewClusters, "clusters")
	}
	for _, name := range []string{"clusters", "k8s"} {
		if got, err := Parse(name); err != nil || got != ViewClusters {
			t.Errorf("Parse(%q) = (%q, %v), want ViewClusters", name, got, err)
		}
	}
	for _, input := range []string{"clusters", "k8s", ":clusters", ":k8s", ":K8S", "Clusters", "  :k8s  "} {
		if cmd := ParseCommand(input); cmd.Type != CommandView || cmd.View != ViewClusters {
			t.Errorf("ParseCommand(%q) = %+v, want the view command for ViewClusters", input, cmd)
		}
	}
}

func TestKindIsNotACommand(t *testing.T) {
	for _, input := range []string{"kind", ":kind", "KIND", ":Kind", "kind clusters", "kind-cluster"} {
		if cmd := ParseCommand(input); cmd.Type != CommandUnknown {
			t.Errorf("ParseCommand(%q) = %+v, want an unknown command: there is no alias `kind`", input, cmd)
		}
	}
	// Parse (the form default_view is read with) answers an empty view, not an error, for a name it does
	// not know: what matters is that it names no view.
	if view, _ := Parse("kind"); view != "" {
		t.Errorf("Parse(\"kind\") = %q, want no view", view)
	}

	for _, e := range Entries() {
		for _, spelling := range append([]string{e.Name}, e.Aliases...) {
			if strings.EqualFold(spelling, "kind") {
				t.Errorf("entry %q has the spelling %q: no command or alias names the cluster tool", e.Name, spelling)
			}
		}
	}
	for alias := range GetAliases() {
		if strings.EqualFold(alias, "kind") {
			t.Errorf("GetAliases() holds %q", alias)
		}
	}
	if slices.ContainsFunc(FullNames(), func(n string) bool { return strings.EqualFold(n, "kind") }) {
		t.Error("FullNames() holds kind")
	}

	// The palette: typing it finds nothing exact, and in particular not the Clusters view.
	got := NewSuggester().Suggest("kind")
	for _, e := range got.Entries {
		if strings.EqualFold(e.Name, "kind") {
			t.Errorf("the palette proposes %q for kind", e.Name)
		}
	}
	if len(got.Entries) > 0 && got.Entries[0].Name == "clusters" {
		t.Errorf("the palette ranks clusters first for kind: %v", names(got.Entries))
	}
}

func TestTheClustersEntry(t *testing.T) {
	var found *Entry
	for _, e := range Entries() {
		if e.Name == "clusters" {
			found = &e
		}
	}
	if found == nil {
		t.Fatal("no clusters entry in the registry")
	}
	if found.Kind != KindView || !slices.Equal(found.Aliases, []string{"k8s"}) || found.Arg != "" {
		t.Errorf("entry = %+v, want a view with the one alias k8s and no argument", *found)
	}
	if want := "Local Kubernetes clusters and their nodes"; found.Description != want {
		t.Errorf("Description = %q, want %q", found.Description, want)
	}
	if n := utf8.RuneCountInString(found.Description); n > MaxDescriptionLen {
		t.Errorf("the description is %d runes, max %d", n, MaxDescriptionLen)
	}
	if got := found.ListAlias(); got != "k8s" {
		t.Errorf("ListAlias() = %q, want k8s", got)
	}
	for _, list := range [][]string{ViewNames(), FullNames(), AllViewNames()} {
		if !slices.Contains(list, "clusters") {
			t.Errorf("%v does not hold clusters", list)
		}
	}
}

func TestThePaletteFindsTheClustersViewByItsNameAndItsAlias(t *testing.T) {
	for _, in := range []string{"cl", "clu", "clusters", "k8", "k8s"} {
		got := NewSuggester().Suggest(in)
		if len(got.Entries) == 0 || got.Entries[0].Name != "clusters" {
			t.Errorf("Suggest(%q) first = %v, want clusters first", in, names(got.Entries))
		}
	}
}

// The page of the commands lists the view, with its alias (the architecture notes are held by
// TestEveryDocumentedCommandParsesToWhatItClaims).
func TestTheCommandsPageListsTheClustersView(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "docs-site", "docs", "reference", "commands.md"))
	if err != nil {
		t.Fatal(err)
	}
	var row string
	for line := range strings.Lines(string(page)) {
		if strings.Contains(line, "| `clusters`") {
			row = line
		}
	}
	if row == "" {
		t.Fatal("docs-site/docs/reference/commands.md has no row for `clusters`")
	}
	if !strings.Contains(row, "`k8s`") {
		t.Errorf("the row %q does not name the alias `k8s`", strings.TrimSpace(row))
	}
	if toolWordOf(row) {
		t.Errorf("the row %q names the cluster tool", strings.TrimSpace(row))
	}
}

// toolWord is the word guard G10 looks for in a text, whole and in any case.
var toolWord = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)

func toolWordOf(s string) bool { return toolWord.MatchString(s) }
