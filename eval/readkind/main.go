// 將考題原始碼逐行分類，輸出與 Python 的零起算行號對齊。
package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"log"
	"os"
	"strings"
)

type line struct {
	Kind     string
	Function int
}

func classify(name, src string) ([]line, error) {
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, name, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	raw := strings.Split(src, "\n")
	rows := make([]line, len(raw))
	index := func(p token.Pos) int { return fs.PositionFor(p, false).Line - 1 }
	for i := range rows {
		rows[i].Kind = "other"
	}
	for _, decl := range file.Decls {
		start, end := index(decl.Pos()), index(decl.End())
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok == token.TYPE {
				for i := start; i <= end; i++ {
					rows[i].Kind = "type"
				}
			}
		case *ast.FuncDecl:
			for i := start; i <= end; i++ {
				rows[i] = line{"signature", start + 1}
				if d.Body != nil && i > index(d.Body.Pos()) {
					rows[i].Kind = "body"
				}
			}
			if d.Body != nil {
				ast.Inspect(d.Body, func(node ast.Node) bool {
					if call, ok := node.(*ast.CallExpr); ok {
						rows[index(call.Lparen)].Kind = "call"
					}
					return true
				})
			}
		}
	}
	for _, group := range file.Comments {
		for _, c := range group.List {
			for i := index(c.Pos()); i <= index(c.End()); i++ {
				if (i != index(c.Pos()) || strings.TrimSpace(raw[i][:fs.PositionFor(c.Pos(), false).Column-1]) == "") &&
					(i != index(c.End()) || strings.TrimSpace(raw[i][fs.PositionFor(c.End(), false).Column-1:]) == "") {
					rows[i].Kind = "comment"
				}
			}
		}
	}
	return rows, nil
}

func main() {
	var files map[string]string
	if err := json.NewDecoder(os.Stdin).Decode(&files); err != nil {
		log.Fatal(err)
	}
	result := map[string][]line{}
	for name, src := range files {
		rows, err := classify(name, src)
		if err != nil {
			log.Fatal(err)
		}
		result[name] = rows
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		log.Fatal(err)
	}
}
