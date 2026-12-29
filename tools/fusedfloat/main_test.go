package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProductRules(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "p.go")
	src := `package p

import "math/rand"

type speed float32

func f(a, b, c float64, s speed, n int) float64 {
	c += a * b
	c = -(a * b) + float64(a*b) - (a * c)
	s = s*s + 1
	c = a*b*2 + c/4
	c *= 2
	n = n*n + 1
	return 0.5*a + c + rand.Float64()
}
`
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	_, exports, err := listPackages("math/rand")
	if err != nil {
		t.Fatal(err)
	}
	pkg := []listedPackage{{Dir: dir, ImportPath: "p", GoFiles: []string{"p.go"}}}
	for _, c := range []struct {
		name string
		rule func(*source) []insertion
		want string
	}{
		// Inexact products in a sum, including one that is then doubled.
		{"inexact", roundProducts, `package p

import "math/rand"

type speed float32

func f(a, b, c float64, s speed, n int) float64 {
	c += float64(a * b)
	c = -float64(a*b) + float64(a*b) - float64(a*c)
	s = speed(s*s) + 1
	c = float64(a*b)*2 + c/4
	c *= 2
	n = n*n + 1
	return 0.5*a + c + rand.Float64()
}
`},
		// Exact scaling and library results, for the check's overlay only.
		{"exact", roundExactProducts, `package p

import "math/rand"

type speed float32

func f(a, b, c float64, s speed, n int) float64 {
	c += a * b
	c = -(a * b) + float64(a*b) - (a * c)
	s = s*s + 1
	c = float64(a*b*2) + float64(c/4)
	c = float64(c * 2)
	n = n*n + 1
	return float64(0.5*a) + c + float64(rand.Float64())
}
`},
	} {
		edited, err := editPackages(pkg, exports, c.rule)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(edited[path]); got != c.want {
			t.Errorf("%s:\n%s", c.name, got)
		}
	}
}

// TestServerRoundsEveryProduct compiles the server for arm64, on any host.
func TestServerRoundsEveryProduct(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the arm64 server")
	}
	t.Chdir("../..")
	packages, exports, err := listPackages("./cmd/mc-go")
	if err != nil {
		t.Fatal(err)
	}
	exact, err := editPackages(packages, exports, roundExactProducts)
	if err != nil {
		t.Fatal(err)
	}
	sites, err := fusedSites("./cmd/mc-go", exact)
	if err != nil {
		t.Fatal(err)
	}
	for _, site := range sites {
		t.Error(site)
	}
}
