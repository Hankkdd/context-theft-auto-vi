// 考題用的唯讀工具，只輸出指定檔案中符合條件的宣告。
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log"
	"os"
	"regexp"
	"strings"
)

func main() {
	if len(os.Args) < 4 || (os.Args[1] != "decl" && os.Args[1] != "match") {
		log.Fatal("outline decl|match REGEXP FILE...")
	}
	pattern := regexp.MustCompile(os.Args[2])
	for _, name := range os.Args[3:] {
		if !strings.HasSuffix(name, ".go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			log.Fatal(err)
		}
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, name, src, parser.ParseComments)
		if err != nil {
			log.Fatal(err)
		}
		for _, d := range file.Decls {
			start, end := d.Pos(), d.End()
			switch v := d.(type) {
			case *ast.FuncDecl:
				if v.Doc != nil {
					start = v.Doc.Pos()
				}
				if os.Args[1] == "decl" && v.Body != nil {
					end = v.Body.Pos()
				}
			case *ast.GenDecl:
				if v.Tok == token.IMPORT {
					continue
				}
				if v.Doc != nil {
					start = v.Doc.Pos()
				}
			}
			offset := fs.PositionFor(start, false)
			if pattern.Match(src[offset.Offset:fs.PositionFor(d.End(), false).Offset]) {
				fmt.Printf("%s:%d %s\n", name, offset.Line, src[offset.Offset:fs.PositionFor(end, false).Offset])
			}
		}
	}
}
