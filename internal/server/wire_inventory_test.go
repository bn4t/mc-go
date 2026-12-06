package server

import (
	"encoding/csv"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProtocol776WireInventory(t *testing.T) {
	file, err := os.Open("testdata/protocol776-wire-inventory.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader := csv.NewReader(file)
	reader.Comma = '\t'
	rows, err := reader.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	header := []string{"state", "direction", "packet", "id", "coverage", "evidence", "scope"}
	if len(rows) == 0 || !slices.Equal(rows[0], header) {
		t.Fatalf("unexpected inventory header, want %v", header)
	}
	if len(rows)-1 != len(officialPackets) {
		t.Fatalf("inventory contains %d packets, want %d", len(rows)-1, len(officialPackets))
	}

	files := map[string]map[string]bool{}
	seen := map[string]bool{}
	counts := map[string]int{}
	for i, row := range rows[1:] {
		packet := officialPackets[i]
		want := []string{packet.State, packet.Dir, "minecraft:" + packet.Name, fmt.Sprintf("0x%02x", packet.ID)}
		if !slices.Equal(row[:4], want) {
			t.Errorf("row %d identifies %v, want %v", i+2, row[:4], want)
		}
		counts[row[4]]++
		switch row[4] {
		case "open":
			if row[5] != "" {
				t.Errorf("row %d has evidence with open coverage", i+2)
			}
		case "checked", "partial":
			if row[5] == "" || row[6] == "" {
				t.Errorf("row %d needs both evidence and an assertion scope", i+2)
				continue
			}
			for _, reference := range strings.Split(row[5], ",") {
				if !seen[reference] {
					checkWireInventoryReference(t, reference, files)
					seen[reference] = true
				}
			}
		default:
			t.Errorf("row %d has unknown coverage %q", i+2, row[4])
		}
	}
	t.Logf("protocol 776 payload evidence: %d checked, %d partial, %d open", counts["checked"], counts["partial"], counts["open"])
}

func checkWireInventoryReference(t *testing.T, reference string, files map[string]map[string]bool) {
	t.Helper()
	path, name, ok := strings.Cut(reference, "#")
	path = filepath.FromSlash(path)
	if !ok || !filepath.IsLocal(path) || !strings.HasSuffix(path, "_test.go") || !strings.HasPrefix(name, "Test") {
		t.Errorf("invalid wire test reference %q", reference)
		return
	}
	tests, cached := files[path]
	if !cached {
		parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", path), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Errorf("read wire test %q: %v", path, err)
			files[path] = nil
			return
		}
		tests = map[string]bool{}
		for _, decl := range parsed.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
				tests[fn.Name.Name] = true
			}
		}
		files[path] = tests
	}
	if !tests[name] {
		t.Errorf("wire test reference %q names no test in its file", reference)
	}
}
