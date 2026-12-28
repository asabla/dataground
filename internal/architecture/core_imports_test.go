package architecture_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestDomainAndLifecycleKeepInfrastructureOutsideTheCore(t *testing.T) {
	const project = "github.com/asabla/dataground/internal/"
	for _, directory := range []string{"domain", "lifecycle"} {
		t.Run(directory, func(t *testing.T) {
			fset := token.NewFileSet()
			root := os.DirFS(filepath.Join("..", directory))
			err := fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
					return nil
				}
				src, err := fs.ReadFile(root, path)
				if err != nil {
					return err
				}
				file, err := parser.ParseFile(fset, path, src, parser.ImportsOnly)
				if err != nil {
					return err
				}
				for _, declaration := range file.Imports {
					dependency, err := strconv.Unquote(declaration.Path.Value)
					if err != nil {
						return err
					}
					switch dependency {
					case project + "domain", project + "lifecycle/invocation", project + "lifecycle/publication":
						continue
					case "github.com/santhosh-tekuri/jsonschema/v6":
						// Domain uses the pinned pure JSON Schema validator.
						if directory == "domain" {
							continue
						}
					case "database/sql", "database/sql/driver", "net/http":
						// SQL and HTTP are composition boundaries even in the standard library.
					default:
						first, _, _ := strings.Cut(dependency, "/")
						if !strings.Contains(first, ".") {
							continue
						}
					}
					t.Errorf("%s imports infrastructure %q", fset.Position(declaration.Pos()), dependency)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
