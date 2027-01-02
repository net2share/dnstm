package testutil

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

// Transports returns every transport: the constants of type TransportType in
// config/tunnel.go, which a new one cannot do without. It must be declared like
// the others there. dnstm itself has no list of them, only one in each place that
// must know them.
func Transports(t *testing.T) (all []config.TransportType) {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for root != "/" {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		root = filepath.Dir(root)
	}
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, "internal/config/tunnel.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		if kind, ok := spec.Type.(*ast.Ident); ok && kind.Name == "TransportType" {
			for _, value := range spec.Values {
				if text, ok := value.(*ast.BasicLit); ok {
					name, _ := strconv.Unquote(text.Value)
					all = append(all, config.TransportType(name))
				}
			}
		}
		return false
	})
	if len(all) < 2 {
		t.Fatalf("found only these transports in config/tunnel.go: %q", all)
	}
	return all
}
