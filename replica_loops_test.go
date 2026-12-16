package huddle

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// replicaLoopDirs are the trees whose background loops must declare whether
// they are safe on every API replica.
var replicaLoopDirs = []string{"server", "cmd/huddle-go", "files", "harness/runtime"}

// TestBackgroundLoopsDeclareReplicaSafety fails for every background loop in
// replicaLoopDirs that does not carry a replica marker on the line above it:
//
//	// replica-safe: <why>                  runs on every replica
//	// leader: <lock name>                  runs on one replica, under that lock
//	// replica-unsafe: IMM-<issue> <why>    known gap, with the issue that fixes it
//
// A loop is a time.NewTicker or time.Tick call (anchored on its statement), or a
// go func literal whose body has a for or range loop that sleeps, creates a
// timer or waits on a .C channel (anchored on the go statement). Test files are
// not scanned. See docs/design/multiple-replicas.md (P16).
func TestBackgroundLoopsDeclareReplicaSafety(t *testing.T) {
	t.Parallel()
	var loops []replicaLoop
	for _, dir := range replicaLoopDirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			found, err := scanReplicaLoops(path)
			if err != nil {
				return err
			}
			loops = append(loops, found...)
			return nil
		})
		if err != nil {
			t.Fatalf("scan %s: %v", dir, err)
		}
	}
	if len(loops) == 0 {
		t.Fatal("found no background loops: the scan is broken or the trees moved")
	}
	sort.Slice(loops, func(i, j int) bool {
		if loops[i].file != loops[j].file {
			return loops[i].file < loops[j].file
		}
		return loops[i].line < loops[j].line
	})
	for _, l := range loops {
		switch {
		case l.marker == "":
			t.Errorf("%s:%d: background loop has no replica marker on the line above; add // replica-safe: <why>, // leader: <lock name>, or // replica-unsafe: IMM-<issue> <why>", l.file, l.line)
		case !validReplicaMarker(l.marker):
			t.Errorf("%s:%d: malformed replica marker %q", l.file, l.line, l.marker)
		}
	}
}

// replicaLoop is one background loop: where it starts and the marker comment
// found on the line above it ("" when there is none).
type replicaLoop struct {
	file   string
	line   int
	marker string
}

// scanReplicaLoops parses one file and returns its background loops.
func scanReplicaLoops(path string) ([]replicaLoop, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return nil, err
	}

	var stmts []ast.Stmt
	var tickers []*ast.CallExpr
	var anchors []token.Pos
	var goBodies []ast.Node
	ast.Inspect(file, func(n ast.Node) bool {
		// *ast.GoStmt is also an ast.Stmt, so it is matched first.
		switch x := n.(type) {
		case *ast.GoStmt:
			stmts = append(stmts, x)
			if lit, ok := x.Call.Fun.(*ast.FuncLit); ok && hasTimedLoop(lit.Body) {
				anchors = append(anchors, x.Pos())
				goBodies = append(goBodies, lit)
			}
		case ast.Stmt:
			stmts = append(stmts, x)
		case *ast.CallExpr:
			if isTickerCall(x) {
				tickers = append(tickers, x)
			}
		}
		return true
	})

	// A ticker created inside a go func that is already a loop is covered by
	// that go statement's marker.
	for _, call := range tickers {
		if insideAny(call, goBodies) {
			continue
		}
		if s := innermostStmt(stmts, call); s != nil {
			anchors = append(anchors, s.Pos())
		}
	}

	markers := map[int]string{}
	for _, c := range commentsOf(file) {
		markers[fset.Position(c.Pos()).Line] = c.Text
	}

	seen := map[int]bool{}
	var out []replicaLoop
	for _, pos := range anchors {
		p := fset.Position(pos)
		if seen[p.Line] {
			continue
		}
		seen[p.Line] = true
		out = append(out, replicaLoop{file: path, line: p.Line, marker: markers[p.Line-1]})
	}
	return out, nil
}

// commentsOf lists every comment in the file, including those inside groups.
func commentsOf(file *ast.File) []*ast.Comment {
	var all []*ast.Comment
	for _, g := range file.Comments {
		all = append(all, g.List...)
	}
	return all
}

// isTickerCall reports whether call is time.NewTicker(...) or time.Tick(...).
func isTickerCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "time" {
		return false
	}
	return sel.Sel.Name == "NewTicker" || sel.Sel.Name == "Tick"
}

// hasTimedLoop reports whether a for or range loop in body sleeps, creates a
// timer or ticker, or waits on a .C channel.
func hasTimedLoop(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		switch loop := n.(type) {
		case *ast.ForStmt:
			found = containsTimer(loop)
		case *ast.RangeStmt:
			found = isChanField(loop.X) || containsTimer(loop)
		}
		return !found
	})
	return found
}

// containsTimer reports whether node holds a timed call or a .C receive.
func containsTimer(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if found {
			return false
		}
		switch x := n.(type) {
		case *ast.CallExpr:
			if isTimeCall(x, "Sleep", "After", "NewTimer", "NewTicker", "Tick") {
				found = true
			}
		case *ast.UnaryExpr:
			if x.Op == token.ARROW && isChanField(x.X) {
				found = true
			}
		}
		return !found
	})
	return found
}

// isTimeCall reports whether call is time.<one of names>(...).
func isTimeCall(call *ast.CallExpr, names ...string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "time" {
		return false
	}
	for _, name := range names {
		if sel.Sel.Name == name {
			return true
		}
	}
	return false
}

// isChanField reports whether expr is a selector ending in .C (a timer or
// ticker channel).
func isChanField(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "C"
}

// innermostStmt returns the smallest statement that contains node.
func innermostStmt(stmts []ast.Stmt, node ast.Node) ast.Stmt {
	var best ast.Stmt
	for _, s := range stmts {
		if s.Pos() > node.Pos() || node.End() > s.End() {
			continue
		}
		if best == nil || s.Pos() > best.Pos() || (s.Pos() == best.Pos() && s.End() < best.End()) {
			best = s
		}
	}
	return best
}

// insideAny reports whether node lies within one of the given nodes.
func insideAny(node ast.Node, outer []ast.Node) bool {
	for _, o := range outer {
		if node.Pos() >= o.Pos() && node.End() <= o.End() {
			return true
		}
	}
	return false
}

// validReplicaMarker reports whether a comment is one of the three marker
// kinds with its required text: a reason, a lock name, or an issue and reason.
func validReplicaMarker(comment string) bool {
	text := strings.TrimSpace(strings.TrimPrefix(comment, "//"))
	if rest, ok := strings.CutPrefix(text, "replica-safe:"); ok {
		return strings.TrimSpace(rest) != ""
	}
	if rest, ok := strings.CutPrefix(text, "leader:"); ok {
		return strings.TrimSpace(rest) != ""
	}
	if rest, ok := strings.CutPrefix(text, "replica-unsafe:"); ok {
		fields := strings.Fields(rest)
		if len(fields) < 2 || !strings.HasPrefix(fields[0], "IMM-") {
			return false
		}
		n, err := strconv.Atoi(strings.TrimPrefix(fields[0], "IMM-"))
		return err == nil && n > 0
	}
	return false
}
