package validate

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Every validator (an exported function that returns an error) has its fuzz
// test, named after it: Hostname, FuzzHostname.
func TestEveryValidatorIsFuzzed(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var validators []string
	fuzzed := map[string]bool{}
	for _, name := range files {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			if strings.HasSuffix(name, "_test.go") {
				fuzzed[fn.Name.Name] = true
			} else if fn.Name.IsExported() && returnsError(fn) {
				validators = append(validators, fn.Name.Name)
			}
		}
	}
	if len(validators) == 0 {
		t.Fatal("no validator found")
	}
	for _, v := range validators {
		if !fuzzed["Fuzz"+v] {
			t.Errorf("%s has no fuzz test: add Fuzz%s", v, v)
		}
	}
}

func returnsError(fn *ast.FuncDecl) bool {
	if fn.Type.Results == nil {
		return false
	}
	for _, r := range fn.Type.Results.List {
		if id, ok := r.Type.(*ast.Ident); ok && id.Name == "error" {
			return true
		}
	}
	return false
}

// fuzzInert checks that what a validator accepts is inert text.
func fuzzInert(f *testing.F, valid func(string) error, seeds ...string) {
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if valid(s) == nil {
			assertInert(t, s)
		}
	})
}

func FuzzZone(f *testing.F)          { fuzzInert(f, Zone, "example.com", "*.example.com", "a..b") }
func FuzzContainerName(f *testing.F) { fuzzInert(f, ContainerName, "media-jellyfin-1", "../x", "a b") }
func FuzzStackName(f *testing.F)     { fuzzInert(f, StackName, "media", "Media", "a/b") }

func FuzzDuration(f *testing.F) {
	for _, s := range []string{"30s", "1m", "1h30m", "-1s", "{env.X}"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if Duration(s) != nil {
			return
		}
		assertInert(t, s)
		if _, err := time.ParseDuration(s); err != nil {
			t.Fatalf("accepted %q, which is no duration", s)
		}
	})
}

func FuzzPort(f *testing.F) {
	for _, p := range []int{-1, 0, 1, 65535, 65536} {
		f.Add(p)
	}
	f.Fuzz(func(t *testing.T, p int) {
		if Port(p) == nil && (p < 1 || p > 65535) {
			t.Fatalf("accepted port %d", p)
		}
	})
}
