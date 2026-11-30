package cluster_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// OC-59b1 review: Cluster.Name and Node.Name are text the engine or the tool printed, not DevDesk's
// own: a view that draws them goes through components.Printable (control and bidirectional
// characters, length). The one place that tells a reader of the type is the comment of the field,
// so the test reads that comment through go/parser: it fails if either field loses it.
// Robust on purpose: it looks for two words ("untrusted" and "Printable"), not a sentence.
func TestTheNamesOfAClusterAndOfANodeSayTheyAreUntrustedText(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "types.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"Cluster": false, "Node": false}
	ast.Inspect(f, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok {
			return true
		}
		st, ok := spec.Type.(*ast.StructType)
		if _, wanted := want[spec.Name.Name]; !ok || !wanted {
			return true
		}
		for _, field := range st.Fields.List {
			if len(field.Names) != 1 || field.Names[0].Name != "Name" {
				continue
			}
			want[spec.Name.Name] = true
			var text strings.Builder
			if field.Doc != nil {
				text.WriteString(field.Doc.Text())
			}
			if field.Comment != nil {
				text.WriteString(field.Comment.Text())
			}
			doc := strings.ToLower(text.String())
			if !strings.Contains(doc, "untrusted") || !strings.Contains(doc, "printable") {
				t.Errorf("%s.Name is documented %q, want it to say the text is untrusted (from the engine or the tool) and is drawn through components.Printable",
					spec.Name.Name, strings.TrimSpace(text.String()))
			}
		}
		return true
	})
	for typ, seen := range want {
		if !seen {
			t.Errorf("type %s with a Name field not found in types.go", typ)
		}
	}
}
