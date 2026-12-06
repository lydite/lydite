package contract

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Every enum type's JSONSchemaEnum method returns a list that must name each
// constant declared with that type: a constant left out of the list is a value
// the schema rejects although the code writes it.
func TestEveryEnumListNamesAllItsConstants(t *testing.T) {
	fset := token.NewFileSet()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}

	constants := map[string][]string{} // type name -> constant names
	lists := map[string][]string{}     // list variable -> element names
	listOf := map[string]string{}      // type name -> list variable its JSONSchemaEnum returns

	for _, file := range files {
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					switch d.Tok {
					case token.CONST:
						id, ok := vs.Type.(*ast.Ident)
						if !ok {
							continue
						}
						for _, n := range vs.Names {
							constants[id.Name] = append(constants[id.Name], n.Name)
						}
					case token.VAR:
						for i, n := range vs.Names {
							if i >= len(vs.Values) {
								continue
							}
							lit, ok := vs.Values[i].(*ast.CompositeLit)
							if !ok {
								continue
							}
							for _, e := range lit.Elts {
								if id, ok := e.(*ast.Ident); ok {
									lists[n.Name] = append(lists[n.Name], id.Name)
								}
							}
						}
					}
				}
			case *ast.FuncDecl:
				if d.Name.Name != "JSONSchemaEnum" || d.Recv == nil || len(d.Recv.List) != 1 || d.Body == nil {
					continue
				}
				recv, ok := d.Recv.List[0].Type.(*ast.Ident)
				if !ok || len(d.Body.List) != 1 {
					continue
				}
				ret, ok := d.Body.List[0].(*ast.ReturnStmt)
				if !ok || len(ret.Results) != 1 {
					continue
				}
				if id, ok := ret.Results[0].(*ast.Ident); ok {
					listOf[recv.Name] = id.Name
				}
			}
		}
	}

	if len(listOf) == 0 {
		t.Fatal("no JSONSchemaEnum method found")
	}
	for typ, list := range listOf {
		declared := constants[typ]
		if len(declared) == 0 {
			t.Errorf("%s declares no constants, yet %s lists its values", typ, list)
			continue
		}
		listed := map[string]bool{}
		for _, name := range lists[list] {
			listed[name] = true
		}
		var missing []string
		for _, name := range declared {
			if !listed[name] {
				missing = append(missing, name)
			}
		}
		sort.Strings(missing)
		if len(missing) > 0 {
			t.Errorf("%s omits %s", list, strings.Join(missing, ", "))
		}
	}
}
