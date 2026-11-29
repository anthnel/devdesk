package command

import (
	"slices"
	"testing"
)

// OC-48 (DEVDESK-859): `:pull <image>`. The parser only SPLITS the line: it launches nothing
// and judges nothing (Rule 110). Whether the reference is acceptable is
// imagepull.ValidateReference's, asked by the router, so an empty or malformed argument
// parses to a pull with the arguments as typed and the refusal comes later, with its footer.

func TestParseCommandPull(t *testing.T) {
	tests := []struct {
		name  string
		input string
		args  []string
	}{
		{"with the colon", ":pull nginx:1.27", []string{"nginx:1.27"}},
		{"without the colon", "pull nginx:1.27", []string{"nginx:1.27"}},
		{"the command word is case-insensitive", ":PULL nginx:1.27", []string{"nginx:1.27"}},
		{"the argument keeps the case typed", ":pull Nginx:1.27", []string{"Nginx:1.27"}},
		{"surrounding blanks", "  :pull   nginx:1.27  ", []string{"nginx:1.27"}},
		{"a registry host with a port", ":pull registry.example.com:5000/team/app:v1", []string{"registry.example.com:5000/team/app:v1"}},
		{"no argument", ":pull", nil},
		{"only blanks after it", ":pull   ", nil},
		{"several arguments are all kept, for the router to refuse", ":pull nginx 1.27", []string{"nginx", "1.27"}},
		{"an option is an argument like another, for the rule to refuse", ":pull --all-tags nginx", []string{"--all-tags", "nginx"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseCommand(tt.input)
			if got.Type != CommandPull {
				t.Fatalf("ParseCommand(%q).Type = %q, want %q", tt.input, got.Type, CommandPull)
			}
			if got.View != "" {
				t.Errorf("a pull names no view, got %q", got.View)
			}
			if !slices.Equal(got.Args, tt.args) {
				t.Errorf("ParseCommand(%q).Args = %q, want %q", tt.input, got.Args, tt.args)
			}
		})
	}
}

// `pull` is a word of its own: a longer or shorter word is not it.
func TestOnlyThePullWordIsAPull(t *testing.T) {
	for _, input := range []string{":pul nginx", ":pulls nginx", ":p nginx", ":image-pull nginx"} {
		if got := ParseCommand(input); got.Type == CommandPull {
			t.Errorf("ParseCommand(%q) is a pull", input)
		}
	}
}

func TestPullIsInTheRegistryAsAnActionThatTakesAnImage(t *testing.T) {
	var pull *Entry
	for _, e := range Entries() {
		if e.Name == "pull" {
			pull = &e
		}
	}
	if pull == nil {
		t.Fatal("no pull entry in the registry: ctrl+p could not list or complete it")
	}
	if pull.Kind != KindAction {
		t.Errorf("pull.Kind = %v, want KindAction (it opens no view)", pull.Kind)
	}
	if !pull.TakesArg() || pull.Label() != "pull <image>" {
		t.Errorf("pull.Label() = %q (takes an argument: %v), want %q", pull.Label(), pull.TakesArg(), "pull <image>")
	}
	if pull.Description == "" {
		t.Error("pull has no description in the palette")
	}
	if !slices.Contains(FullNames(), "pull") {
		t.Errorf("FullNames() = %v lacks pull", FullNames())
	}
	if slices.Contains(ViewNames(), "pull") {
		t.Error("pull is listed as a view: it would be offered as a landing view (app.default_view)")
	}
}

// Completion: the word completes from its prefix, and once followed by a space the input
// is at the argument stage of an entry that takes one (no argument provider: an image
// reference is free text, the palette suggests nothing for it).
func TestPullCompletes(t *testing.T) {
	got := NewSuggester().Suggest("pul")
	if len(got.Entries) == 0 || got.Entries[0].Name != "pull" {
		t.Errorf("Suggest(%q) = %v, want pull first", "pul", names(got.Entries))
	}

	got = NewSuggester().Suggest("pull nginx:1.27")
	if got.Stage != StageArgument {
		t.Errorf("Suggest(%q).Stage = %v, want StageArgument", "pull nginx:1.27", got.Stage)
	}
	if len(got.Entries) != 1 || got.Entries[0].Name != "pull" {
		t.Errorf("Suggest(%q).Entries = %v, want just pull", "pull nginx:1.27", names(got.Entries))
	}
	if len(got.Args) != 0 {
		t.Errorf("Suggest(%q).Args = %v, want no suggestion for free text", "pull nginx:1.27", got.Args)
	}
}

// Rule 114: the list of commands the documentation gives names pull, with the form it is typed.
func TestPullIsDocumented(t *testing.T) {
	documented := false
	for _, doc := range readDocumentedCommands(t) {
		for _, spelling := range doc.spellings {
			if bare(spelling) == "pull" {
				documented = true
			}
		}
	}
	if !documented {
		t.Errorf("%s does not list `pull <image>` under %q", docPath(), docListIntro)
	}
}
