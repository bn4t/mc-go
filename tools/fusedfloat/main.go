// Command fusedfloat finds and rounds floating-point products that Go may fuse
// with a following addition.
//
// Go permits x*y + z to round once on targets with a fused multiply-add
// (arm64, amd64 with GOAMD64=v3, ppc64, s390x, riscv64). Java rounds the
// product first, so a fused result differs from vanilla in its last digit. An
// explicit conversion, float64(x*y) + z, rounds the product on every target.
//
//	go run ./tools/fusedfloat          # list fused instructions, exit 1 if any
//	go run ./tools/fusedfloat -w       # add the missing conversions first
//
// The rewrite covers products written directly inside a sum. The check
// disassembles an arm64 build, so it also reports products that reach a sum
// through a variable or an inlined call; round those by hand.
//
// The compiler also turns x*2 into x+x, so a product inside it counts as an
// operand of a sum. Otherwise scaling by a power of two is exact, so fusing it cannot change a result. The
// rewrite leaves those products alone, and the check builds through an overlay
// that rounds them, which keeps them out of its report. Neither step writes to
// the working tree without -w.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/constant"
	"go/format"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type listedPackage struct {
	Dir, ImportPath, Export string
	GoFiles                 []string
	Standard                bool
}

func main() {
	log.SetFlags(0)
	write := flag.Bool("w", false, "round direct products in place before checking")
	flag.Parse()
	packages, exports, err := listPackages("./cmd/mc-go")
	if err != nil {
		log.Fatal(err)
	}
	if *write {
		edited, err := editPackages(packages, exports, roundProducts)
		if err != nil {
			log.Fatal(err)
		}
		for path, src := range edited {
			if err := os.WriteFile(path, src, 0o644); err != nil {
				log.Fatal(err)
			}
		}
	}
	exact, err := editPackages(packages, exports, roundExactProducts)
	if err != nil {
		log.Fatal(err)
	}
	sites, err := fusedSites("./cmd/mc-go", exact)
	if err != nil {
		log.Fatal(err)
	}
	for _, site := range sites {
		fmt.Println(site)
	}
	if len(sites) > 0 {
		log.Fatalf("%d fused sites", len(sites))
	}
}

// listPackages returns the module packages target needs and the export data of
// every dependency.
func listPackages(target string) ([]listedPackage, map[string]string, error) {
	cmd := exec.Command("go", "list", "-deps", "-export", "-json=Dir,ImportPath,Export,GoFiles,Standard", target)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, nil, err
	}
	exports := map[string]string{}
	var packages []listedPackage
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var p listedPackage
		if err := dec.Decode(&p); err == io.EOF {
			return packages, exports, nil
		} else if err != nil {
			return nil, nil, err
		}
		exports[p.ImportPath] = p.Export
		if !p.Standard {
			packages = append(packages, p)
		}
	}
}

// source is one parsed file with the type information of its package.
type source struct {
	fset *token.FileSet
	pkg  *types.Package
	info *types.Info
	file *ast.File
	text []byte
}

type insertion struct {
	at   int
	text string
}

// editPackages applies the insertions rule picks and returns the changed files.
func editPackages(packages []listedPackage, exports map[string]string, rule func(*source) []insertion) (map[string][]byte, error) {
	edited := map[string][]byte{}
	lookup := func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) }
	for _, p := range packages {
		fset := token.NewFileSet()
		var files []*ast.File
		for _, name := range p.GoFiles {
			file, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.ParseComments|parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			files = append(files, file)
		}
		info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}
		conf := types.Config{Importer: importer.ForCompiler(fset, "gc", lookup)}
		pkg, err := conf.Check(p.ImportPath, fset, files, info)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			path := fset.Position(file.Pos()).Filename
			text, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			edits := rule(&source{fset, pkg, info, file, text})
			if len(edits) == 0 {
				continue
			}
			out := splice(text, edits)
			if formatted, err := format.Source(text); err == nil && bytes.Equal(formatted, text) {
				if out, err = format.Source(out); err != nil {
					return nil, err
				}
			}
			edited[path] = out
		}
	}
	return edited, nil
}

func splice(text []byte, edits []insertion) []byte {
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].at < edits[j].at })
	var out bytes.Buffer
	last := 0
	for _, e := range edits {
		out.Write(text[last:e.at])
		out.WriteString(e.text)
		last = e.at
	}
	out.Write(text[last:])
	// A NUL marks the "=" of a rewritten compound assignment for removal.
	return bytes.ReplaceAll(out.Bytes(), []byte("\x00="), nil)
}

// floatName returns the source name of a non-constant floating type, or "".
func (s *source) floatName(e ast.Expr) string {
	tv := s.info.Types[e]
	if tv.Type == nil || tv.Value != nil {
		return ""
	}
	if basic, ok := tv.Type.Underlying().(*types.Basic); !ok || basic.Info()&types.IsFloat == 0 {
		return ""
	}
	return types.TypeString(tv.Type, types.RelativeTo(s.pkg))
}

// round wraps e in a conversion to its own type, reusing its parentheses.
func (s *source) round(e ast.Expr) []insertion {
	name := s.floatName(e)
	start, end := s.fset.Position(e.Pos()).Offset, s.fset.Position(e.End()).Offset
	if _, paren := e.(*ast.ParenExpr); paren {
		return []insertion{{start, name}}
	}
	return []insertion{{start, name + "("}, {end, ")"}}
}

func (s *source) powerOfTwo(e ast.Expr) bool {
	value := s.info.Types[e].Value
	if value == nil {
		return false
	}
	f, _ := constant.Float64Val(constant.ToFloat(value))
	if basic, ok := s.info.Types[e].Type.Underlying().(*types.Basic); ok && basic.Kind() == types.Float32 {
		f = float64(float32(f))
	}
	fraction, _ := math.Frexp(f)
	return math.Abs(fraction) == .5
}

// scaled reports a product or quotient that only changes the exponent.
func (s *source) scaled(op token.Token, x, y ast.Expr) bool {
	switch op {
	case token.MUL, token.MUL_ASSIGN:
		return s.powerOfTwo(x) || s.powerOfTwo(y)
	case token.QUO, token.QUO_ASSIGN:
		return s.powerOfTwo(y)
	}
	return false
}

// roundProducts rounds every inexact product that is an operand of a sum.
func roundProducts(s *source) []insertion {
	if ast.IsGenerated(s.file) {
		return nil
	}
	var edits []insertion
	operand := func(e ast.Expr) {
		outer := e
		for {
			if p, ok := e.(*ast.ParenExpr); ok {
				e = p.X
			} else if u, ok := e.(*ast.UnaryExpr); ok && (u.Op == token.SUB || u.Op == token.ADD) {
				e = u.X
				outer = e
			} else {
				break
			}
		}
		product, ok := e.(*ast.BinaryExpr)
		if ok && product.Op == token.MUL && s.floatName(product) != "" && !s.scaled(product.Op, product.X, product.Y) {
			edits = append(edits, s.round(outer)...)
		}
	}
	ast.Inspect(s.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BinaryExpr:
			if n.Op == token.ADD || n.Op == token.SUB || s.doubles(n) {
				operand(n.X)
				operand(n.Y)
			}
		case *ast.AssignStmt:
			if n.Tok == token.ADD_ASSIGN || n.Tok == token.SUB_ASSIGN {
				operand(n.Rhs[0])
			}
		}
		return true
	})
	return edits
}

// doubles reports x*2, which the compiler computes as x+x. A product inside it
// can therefore fuse as well.
func (s *source) doubles(n *ast.BinaryExpr) bool {
	return n.Op == token.MUL && s.floatName(n) != "" && (s.two(n.X) || s.two(n.Y))
}

func (s *source) two(e ast.Expr) bool {
	value := s.info.Types[e].Value
	if value == nil {
		return false
	}
	f, _ := constant.Float64Val(constant.ToFloat(value))
	return math.Abs(f) == 2
}

// roundExactProducts rounds every scaling by a power of two, and every
// floating result of the standard library, whose random draws end in one.
func roundExactProducts(s *source) []insertion {
	var edits []insertion
	ast.Inspect(s.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BinaryExpr:
			if s.floatName(n) != "" && s.scaled(n.Op, n.X, n.Y) {
				edits = append(edits, s.round(n)...)
			}
		case *ast.CallExpr:
			if s.floatName(n) != "" && s.standardCall(n) {
				edits = append(edits, s.round(n)...)
			}
		case *ast.AssignStmt:
			// x *= 2 becomes x = float64(x * 2). This text is only compiled.
			if len(n.Rhs) != 1 || s.floatName(n.Lhs[0]) == "" || !s.scaled(n.Tok, n.Lhs[0], n.Rhs[0]) {
				break
			}
			left := s.text[s.fset.Position(n.Lhs[0].Pos()).Offset:s.fset.Position(n.Lhs[0].End()).Offset]
			at := s.fset.Position(n.Lhs[0].Pos()).Offset
			edits = append(edits, insertion{at, fmt.Sprintf("%s = %s(", left, s.floatName(n.Lhs[0]))},
				insertion{s.fset.Position(n.TokPos).Offset + 1, "\x00"},
				insertion{s.fset.Position(n.End()).Offset, ")"})
		}
		return true
	})
	return edits
}

func (s *source) standardCall(call *ast.CallExpr) bool {
	var name *ast.Ident
	switch f := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		name = f.Sel
	case *ast.Ident:
		name = f
	default:
		return false
	}
	f, ok := s.info.Uses[name].(*types.Func)
	return ok && f.Pkg() != nil && !strings.HasPrefix(f.Pkg().Path(), "mc-go/")
}

var (
	symbolLine = regexp.MustCompile(`^TEXT (\S+)`)
	fusedLine  = regexp.MustCompile(`^\s*(\S+:\d+)\s.*\bFN?M(?:ADD|SUB)[SD]\b`)
)

// fusedSites disassembles an arm64 build of target and returns the source
// lines in this module that hold a fused instruction. Overlay replaces files for
// this build only.
func fusedSites(target string, overlay map[string][]byte) ([]string, error) {
	dir, err := os.MkdirTemp("", "fusedfloat")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	replace := map[string]string{}
	for path, src := range overlay {
		replacement := filepath.Join(dir, fmt.Sprintf("%d.go", len(replace)))
		if err := os.WriteFile(replacement, src, 0o600); err != nil {
			return nil, err
		}
		replace[path] = replacement
	}
	config, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return nil, err
	}
	overlayFile, binary := filepath.Join(dir, "overlay.json"), filepath.Join(dir, "arm64")
	if err := os.WriteFile(overlayFile, config, 0o600); err != nil {
		return nil, err
	}
	build := exec.Command("go", "build", "-overlay", overlayFile, "-o", binary, target)
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH=arm64", "CGO_ENABLED=0")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		return nil, err
	}
	dump := exec.Command("go", "tool", "objdump", "-s", `^(mc-go/|main\.)`, binary)
	dump.Stderr = os.Stderr
	pipe, err := dump.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := dump.Start(); err != nil {
		return nil, err
	}
	explicit, err := explicitFusions()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	symbol := ""
	lines := bufio.NewScanner(pipe)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		if m := symbolLine.FindStringSubmatch(lines.Text()); m != nil {
			symbol = m[1]
		} else if m := fusedLine.FindStringSubmatch(lines.Text()); m != nil && !explicit[m[1]] {
			seen[m[1]+" "+strings.TrimPrefix(symbol, "mc-go/internal/")] = true
		}
	}
	if err := lines.Err(); err != nil {
		return nil, err
	}
	if err := dump.Wait(); err != nil {
		return nil, err
	}
	var sites []string
	for site := range seen {
		sites = append(sites, site)
	}
	sort.Strings(sites)
	return sites, nil
}

// explicitFusions finds the lines that call math.FMA for an exact product.
func explicitFusions() (map[string]bool, error) {
	lines := map[string]bool{}
	err := filepath.WalkDir("internal", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".go" {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(src), "\n") {
			if strings.Contains(line, "math.FMA(") {
				lines[fmt.Sprintf("%s:%d", filepath.Base(path), i+1)] = true
			}
		}
		return nil
	})
	return lines, err
}
