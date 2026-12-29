package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"
)

func TestAPIVisibility(t *testing.T) {
	const source = "package example\n" +
		"const ID = 1\n" +
		"type Config struct { App string `json:\"app\"`; Version int }\n" +
		"type Host struct { data string }\n" +
		"func (Host) Call(Config) error { return nil }\n" +
		"type Scope interface { End() error }\n"
	api := func(body string) []string {
		t.Helper()
		fs := token.NewFileSet()
		f, err := parser.ParseFile(fs, "api.go", body, 0)
		if err != nil {
			t.Fatal(err)
		}
		p, err := new(types.Config).Check("example.test/pkg", fs, []*ast.File{f}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return exports(p)
	}
	original := api(source)
	for _, change := range [][2]string{
		{"package example", "package renamed"},
		{"ID = 1", "ID = 2"},
		{"App string", "App []byte"},
		{"json:", "toml:"},
		{"Version int", "Version int; private int"},
		{"data string", "data []byte"},
		{"(Host) Call", "(*Host) Call"},
		{"Call(Config)", "Call(*Config)"},
		{"End()", "End(string)"},
		{"End()", "stop()"},
		{"ID = 1", "ID = 1\nfunc Added(){}"},
	} {
		if slices.Equal(original, api(strings.Replace(source, change[0], change[1], 1))) {
			t.Errorf("missed %v", change)
		}
	}
	if !slices.Equal(original, api(strings.Replace(source, "data string", "hidden int", 1)+"func private(){}\n")) {
		t.Error("exposed internal representation")
	}
}
