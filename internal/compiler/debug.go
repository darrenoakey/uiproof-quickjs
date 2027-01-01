package compiler

import (
	"math"
	"slices"

	"github.com/darrenoakey/uiproof-quickjs/internal/ast"
	"github.com/darrenoakey/uiproof-quickjs/internal/bytecode"
)

// Code compiled for a debugger.
//
// Each statement a debugger can stop at begins with a debug instruction, and the
// function's Statements say where it is and what is in scope there: the
// bindings a debugger shows, and evaluates code against as a direct eval at
// that point would. Nothing else differs, but that an instruction between
// two statements keeps the two from being fused into one.
//
// What is in scope is V8's: the function's own bindings, and of the
// enclosing functions' those it captures, which its code uses. A binding of
// an enclosing function it does not use is not available where it stops, as
// in Node's debugger, rather than captured for the debugger's sake by every
// function: a bundle's thousands of functions each capturing its module's
// thousands of bindings -- typescript.js's 21,693 under 9,523 -- made
// hundreds of millions of upvalues, tens of gigabytes, and a compile that
// did not end.

// debugStatement begins a statement a debugger can stop at.
func (c *compiler) debugStatement(s ast.Stmt) {
	var debugger uint32
	switch n := s.(type) {
	case *ast.BlockStmt, *ast.EmptyStmt:
		c.recordCoverage(s, "statement-block")
		return
	case *ast.FuncDecl, *ast.LabeledStmt,
		*ast.InstallPrivateMethods, *ast.FieldInit, *ast.ImportDecl, *ast.ExportDecl:
		// Nothing runs where these are written: a function declaration is
		// hoisted, a block or a label is the statements inside it, and an
		// import or export declaration is bound before the module runs.
		return
	case *ast.VarDecl:
		if n.Kind == ast.DeclVar && !slices.ContainsFunc(n.Decls, func(d ast.Declarator) bool { return d.Init != nil }) {
			// `var x;` does nothing where it is written.
			return
		}
	case *ast.DebuggerStmt:
		debugger = 1
	}
	c.debugMarkNode(s, debugger)
}

// debugExpr is a place a debugger can stop that is not a statement: a
// loop's test, or a for loop's update, which a step through a loop stops at
// each time round.
func (c *compiler) debugExpr(e ast.Expr) {
	if c.opts.Debug && e != nil {
		c.debugMarkNode(e, 0)
	}
}

// debugAt is a place a debugger can stop at pos: a for-in or for-of head,
// where each time round the loop takes its next value.
func (c *compiler) debugAt(pos int) {
	if c.opts.Debug {
		c.debugMark(pos, 0)
	}
}

// coverageMark records an actual branch range independently of ordinary
// debugger positions; several nodes with the same start can retain markers.
func (c *compiler) coverageMark(node ast.Node) {
	kind := "branch"
	if c.coverageDropped > 0 {
		kind = "branch-raw"
	}
	c.recordCoverage(node, kind)
}

// coverageContinuation is an actual control-flow successor counter. The
// position-only range is projected with the producer's open-ended rule;
// unlike an unavailable span, its exact endpoint deliberately equals start.
// V8 source-range visitor removes the actual last statement of a
// source-mapped list, omitting empty statements and label wrappers. Lexical
// loops and switches with case-block bindings become synthetic unmapped
// blocks; their inner source statement therefore keeps its continuation.
func coverageMappedLast(body []ast.Stmt) ast.Stmt {
	for i := len(body) - 1; i >= 0; i-- {
		s := body[i]
		if _, empty := s.(*ast.EmptyStmt); empty {
			continue
		}
		for {
			label, ok := s.(*ast.LabeledStmt)
			if !ok {
				break
			}
			s = label.Body
		}
		if _, empty := s.(*ast.EmptyStmt); empty {
			continue
		}
		if coverageSyntheticWrapper(s) {
			return nil
		}
		return s
	}
	return nil
}

func coverageLexicalBindings(node ast.Node) bool {
	switch n := node.(type) {
	case *ast.VarDecl:
		if n.Kind == ast.DeclVar {
			return false
		}
		for _, d := range n.Decls {
			if len(appendPatternNames(nil, d.Target)) > 0 {
				return true
			}
		}
	case *ast.ClassDecl:
		return n.Class.Name != nil
	case *ast.FuncDecl:
		return n.Fn.Name != nil
	}
	return false
}

func coverageSyntheticWrapper(s ast.Stmt) bool {
	switch n := s.(type) {
	case *ast.ForStmt:
		return coverageLexicalBindings(n.Init)
	case *ast.ForInStmt:
		return coverageLexicalBindings(n.Left)
	case *ast.ForOfStmt:
		return coverageLexicalBindings(n.Left)
	case *ast.SwitchStmt:
		for _, clause := range n.Cases {
			for _, statement := range clause.Body {
				if coverageLexicalBindings(statement) {
					return true
				}
			}
		}
	}
	return false
}

func coverageStaticNullForIn(n *ast.ForInStmt) bool {
	_, isNull := n.Right.(*ast.NullLit)
	return isNull
}

func (c *compiler) coverageContinuation(node ast.Stmt) {
	if n, ok := node.(*ast.ForInStmt); ok && coverageStaticNullForIn(n) {
		return
	}
	if !c.opts.Debug || c.opts.sourceSpans == nil || c.coverageDropped > 0 {
		return
	}
	switch node.(type) {
	case *ast.IfStmt, *ast.WhileStmt, *ast.DoWhileStmt, *ast.ForStmt, *ast.ForInStmt, *ast.ForOfStmt, *ast.TryStmt, *ast.SwitchStmt, *ast.BlockStmt, *ast.ReturnStmt, *ast.ThrowStmt, *ast.BreakStmt, *ast.ContinueStmt:
	default:
		return
	}
	span, ok := c.opts.sourceSpans[node]
	if loop, yes := node.(*ast.DoWhileStmt); yes {
		if body, found := c.opts.sourceSpans[loop.Body]; found {
			span.End = body.End
		}
	}
	if !ok || span.End <= span.Start {
		return
	}
	c.coveragePosition(node, span.End, node == c.coverageLast)
}

func (c *compiler) coverageSuspend(node ast.Node, pos int) { c.coveragePosition(node, pos, false) }

func (c *compiler) coveragePosition(node ast.Node, pos int, suppress bool) {
	if !c.opts.Debug || c.opts.sourceSpans == nil || c.coverageDropped > 0 || pos <= node.Pos() {
		return
	}
	if c.coverageContinuationPositions == nil {
		c.coverageContinuationPositions = map[int]bool{}
	}
	// Producer source-range visitor reserves an outermost position before
	// walking children, even if last-statement suppression later removes
	// the outer counter. An inner block must not recreate that singleton.
	if c.coverageContinuationPositions[pos] {
		return
	}
	c.coverageContinuationPositions[pos] = true
	if suppress {
		return
	}
	d := c.fn.Debug
	d.Coverage = append(d.Coverage, bytecode.CoverageRange{Start: int32(pos), End: int32(pos), Kind: "continuation"})
	c.reg.NoteCoverage(node, uint32(len(d.Coverage)-1))
}
func (c *compiler) coverageFinally(n *ast.TryStmt) {
	if !c.opts.Debug || c.opts.sourceSpans == nil || c.coverageDropped > 0 || n.FinallyEnd <= n.FinallyStart {
		return
	}
	d := c.fn.Debug
	d.Coverage = append(d.Coverage, bytecode.CoverageRange{Start: int32(n.FinallyStart), End: int32(n.FinallyEnd), Kind: "finally"})
	c.reg.NoteCoverage(n, uint32(len(d.Coverage)-1))
	if n.Catch != nil {
		if span, ok := c.opts.sourceSpans[n.Catch]; ok {
			c.coveragePosition(n.Catch, span.End, false)
		}
	}
}

// V8 v24.24.0 switch table flags are six unique Smi cases and
// spread < 3*number_of_clauses. Its actual pinned x64 producer is built
// without pointer compression/31-bit Smis, so signed int32 values qualify.
// The selection is coverage-only: native switch execution is unchanged.
func coverageSwitchDuplicates(n *ast.SwitchStmt) map[int]bool {
	first := map[int64]int{}
	var low, high int64
	for i, clause := range n.Cases {
		if clause.Test == nil {
			continue
		}
		value, literal, smi := coverageSwitchLiteral(clause.Test)
		if !literal {
			break
		}
		if !smi {
			continue
		}
		if _, ok := first[value]; ok {
			continue
		}
		if len(first) == 0 {
			low, high = value, value
		} else {
			low = min(low, value)
			high = max(high, value)
		}
		first[value] = i
	}
	if len(first) < 6 || high-low+1 > math.MaxInt32 || high-low+1 >= 3*int64(len(n.Cases)) {
		return nil
	}
	duplicates := map[int]bool{}
	for i, clause := range n.Cases {
		if clause.Test == nil {
			continue
		}
		value, _, smi := coverageSwitchLiteral(clause.Test)
		if firstIndex, ok := first[value]; smi && ok && i != firstIndex {
			duplicates[i] = true
		}
	}
	return duplicates
}
func coverageSwitchLiteral(e ast.Expr) (value int64, literal, smi bool) {
	var number float64
	switch n := e.(type) {
	case *ast.NumberLit:
		number = n.Value
	case *ast.Unary:
		v, ok := n.Operand.(*ast.NumberLit)
		if !ok || n.Op != ast.OpSub {
			return 0, false, false
		}
		number = -v.Value
	case *ast.StringLit, *ast.BoolLit, *ast.NullLit, *ast.BigIntLit:
		return 0, true, false
	default:
		return 0, false, false
	}
	if math.IsNaN(number) || math.IsInf(number, 0) || number < math.MinInt32 || number > math.MaxInt32 || math.Trunc(number) != number {
		return 0, true, false
	}
	return int64(number), true, true
}

// coverageStatementBranches marks the actual bodies on the V8 block
// coverage paths, separately from raw native statement observations.
func (c *compiler) coverageStatementBranches(s ast.Stmt) {
	if !c.opts.Debug || c.coverageDropped > 0 {
		return
	}
	switch n := s.(type) {
	case *ast.IfStmt:
		c.coverageMark(n.Cons)
		if n.Alt != nil {
			c.coverageMark(n.Alt)
		}
	case *ast.WhileStmt:
		c.coverageMark(n.Body)
	case *ast.DoWhileStmt:
		c.coverageMark(n.Body)
	case *ast.ForStmt:
		c.coverageMark(n.Body)
	case *ast.ForInStmt:
		if !coverageStaticNullForIn(n) {
			c.coverageMark(n.Body)
		}
	case *ast.ForOfStmt:
		c.coverageMark(n.Body)
	}
}

// debugMarkNode preserves the original debugger location, and separately
// records the parser's actual source range for the interpreter coverage edge.
func (c *compiler) debugMarkNode(node ast.Node, debugger uint32) {
	c.debugMark(node.Pos(), debugger)
	c.recordCoverage(node, "statement")
}

func (c *compiler) recordCoverage(node ast.Node, kind string) {
	if !c.opts.Debug || c.opts.sourceSpans == nil {
		return
	}
	span, ok := c.opts.sourceSpans[node]
	if !ok {
		span.Start = node.Pos()
	}
	d := c.fn.Debug
	d.Coverage = append(d.Coverage, bytecode.CoverageRange{
		Start: int32(span.Start), End: int32(span.End), Kind: kind,
	})
	c.reg.NoteCoverage(node, uint32(len(d.Coverage)-1))
}

// debugMark records a place at pos a debugger can stop, a statement the
// register code has a debug instruction of.
func (c *compiler) debugMark(pos int, debugger uint32) {
	c.fn.Debug.Statements = append(c.fn.Debug.Statements, bytecode.Statement{
		Pos: int32(pos), Scope: c.debugScope(),
	})
	c.reg.NoteDebug(int32(pos), uint32(len(c.fn.Debug.Statements)-1), debugger != 0)
}

// debugScope records what is in scope at the current position, and returns
// its index in the function's EvalScopes: the last statement's, where
// nothing has changed since.
//
// The scope is the function's own bindings here; finishDebugScopes adds the
// enclosing ones the function captured, once its code is compiled.
func (c *compiler) debugScope() uint32 {
	own, _ := c.ownBindings(make(map[string]bool, len(c.locals)))
	scope := c.scopeOf(own)
	if n := len(c.fn.Debug.Statements); n > 0 {
		last := c.fn.Debug.Statements[n-1].Scope
		if sameEvalScope(&c.fn.EvalScopes[last], &scope) {
			return last
		}
	}
	c.fn.EvalScopes = append(c.fn.EvalScopes, scope)
	return uint32(len(c.fn.EvalScopes) - 1)
}

// sameEvalScope reports whether two scopes are alike in everything.
func sameEvalScope(a, b *bytecode.EvalScope) bool {
	return slices.Equal(a.Bindings, b.Bindings) && a.WithDepth == b.WithDepth &&
		a.Strict == b.Strict && a.AllowSuperProp == b.AllowSuperProp &&
		a.AllowSuperCall == b.AllowSuperCall && a.AllowNewTarget == b.AllowNewTarget &&
		a.VarScopeIsGlobal == b.VarScopeIsGlobal && a.InFieldInit == b.InFieldInit &&
		slices.Equal(a.PrivateNames, b.PrivateNames) && slices.Equal(a.ArgumentNames, b.ArgumentNames)
}

// finishDebugScopes adds to the scope of each place the function can stop
// the bindings of enclosing functions it captured, which are its for the
// whole of its code: its upvalues, after its own bindings, whose names
// shadow them. A private name is left in a scope only where the binding
// holding its key is in it.
func (c *compiler) finishDebugScopes() {
	if c.fn.Debug == nil {
		return
	}
	done := make(map[uint32]bool)
	for _, st := range c.fn.Debug.Statements {
		if done[st.Scope] {
			continue
		}
		done[st.Scope] = true
		scope := &c.fn.EvalScopes[st.Scope]
		seen := make(map[string]bool, len(scope.Bindings)+len(c.fn.Upvalues))
		for _, b := range scope.Bindings {
			seen[b.Name] = true
		}
		bindings := slices.Clip(scope.Bindings)
		for i, u := range c.fn.Upvalues {
			if u.Name == "" || seen[u.Name] {
				continue
			}
			seen[u.Name] = true
			bindings = append(bindings, upvalueBinding(u.Name, uint32(i), u))
		}
		scope.Bindings = bindings
		scope.PrivateNames = slices.DeleteFunc(slices.Clone(scope.PrivateNames), func(p bytecode.EvalPrivateName) bool {
			return !seen[p.Hidden]
		})
	}
}

// finishCoverageEntry records a real function entry instruction, including
// empty functions, so the catalog never infers execution merely from load
// or compilation. The register generator emits it after RGenEntry.
func (c *compiler) finishCoverageEntry() {
	d := c.fn.Debug
	if d == nil || c.opts.sourceSpans == nil {
		return
	}
	start, end := int(c.fn.Start), int(c.fn.Start)+len(c.fn.Text)
	if c.fn.TopLevel {
		start, end = 0, len(c.opts.Text)
	}
	if end <= start {
		end = 0
	}
	d.Coverage = append(d.Coverage, bytecode.CoverageRange{Start: int32(start), End: int32(end), Kind: "function"})
	d.CoverageEntry = uint32(len(d.Coverage))
}
