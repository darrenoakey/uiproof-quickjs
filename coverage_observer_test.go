package quickjs_test

import (
	"strings"
	"testing"

	quickjs "github.com/darrenoakey/uiproof-quickjs"
)

func TestNativeExecutionSpansFollowTakenSourceBranches(t *testing.T) {
	rt := quickjs.New(quickjs.WithDebugger())
	defer rt.Close()
	const text = `function f(flag) {
		if (flag) { return "α"; }
		return "β";
	}
	f(true);`
	var spans []quickjs.ExecutionSpan
	if err := rt.SetExecutionObserver(func(e quickjs.ExecutionSpan) { spans = append(spans, e) }); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.EvalFile("bound:f", text); err != nil {
		t.Fatal(err)
	}
	var good, wrong bool
	for _, e := range spans {
		if e.Name != "bound:f" || e.Text != text || e.End == 0 {
			continue
		}
		if e.Start < 0 || e.End <= e.Start || e.End > len(text) {
			t.Fatalf("bad source interval: %+v", e)
		}
		fragment := strings.TrimSpace(text[e.Start:e.End])
		if fragment == `return "α";` {
			good = true
		}
		if fragment == `return "β";` {
			wrong = true
		}
	}
	if !good || wrong {
		t.Fatalf("taken=%v untaken=%v (%d real events)", good, wrong, len(spans))
	}
	catalog, err := rt.ExecutionCatalog()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range catalog {
		if e.Name == "bound:f" && e.End > e.Start && e.End <= len(text) &&
			strings.TrimSpace(text[e.Start:e.End]) == `return "β";` {
			found = true
		}
	}
	if !found {
		t.Fatal("untaken source statement missing from actual compiler catalog")
	}
}

func TestNativeExecutionSpansRequireInstrumentation(t *testing.T) {
	rt := quickjs.New()
	defer rt.Close()
	if err := rt.SetExecutionObserver(func(quickjs.ExecutionSpan) {}); err == nil {
		t.Fatal("unenrolled runtime accepted coverage observer")
	}
}

// Nested short-circuit and ternary edges remain distinct even where a
// compiler walk records multiple spans at the same source position.
func TestNativeCoverageRetainsNestedBranchRanges(t *testing.T) {
	rt := quickjs.New(quickjs.WithDebugger())
	defer rt.Close()
	const text = `function f(a,b) { return a && (b ? 1 : 2); } f(true,false);`
	var observed []quickjs.ExecutionSpan
	if err := rt.SetExecutionObserver(func(e quickjs.ExecutionSpan) { observed = append(observed, e) }); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.EvalFile("bound:nested", text); err != nil {
		t.Fatal(err)
	}
	catalog, err := rt.ExecutionCatalog()
	if err != nil {
		t.Fatal(err)
	}
	has := func(events []quickjs.ExecutionSpan, fragment string) bool {
		for _, e := range events {
			if e.Name == "bound:nested" && e.Kind == "branch" && e.Start >= 0 && e.End > e.Start && e.End <= len(text) && strings.TrimSpace(text[e.Start:e.End]) == fragment {
				return true
			}
		}
		return false
	}
	// Producer V8 includes the question and colon tokens at branch edges.
	if !has(catalog, "? 1") || !has(catalog, ": 2") || has(observed, "? 1") || !has(observed, ": 2") {
		t.Fatalf("wrong native branch coverage: observed=%d, catalog=%d", len(observed), len(catalog))
	}
}

// Actual repeated scripts retain identity until each script's coverage is
// projected. Catalog slots are exact compiled markers, not source offsets.
func TestNativeCoverageExactCompiledSlotIdentity(t *testing.T) {
	rt := quickjs.New(quickjs.WithDebugger())
	defer rt.Close()
	const text = `(function f(flag) { if (flag) { return "a"; } return "b"; })(flag)`
	type key struct{ script, function, slot int }
	id := func(s quickjs.ExecutionSpan) key { return key{s.ScriptID, s.FunctionID, s.Slot} }
	var observed []quickjs.ExecutionSpan
	if err := rt.SetExecutionObserver(func(s quickjs.ExecutionSpan) { observed = append(observed, s) }); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []bool{true, false} {
		if err := rt.Set("flag", flag); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.EvalFile("bound:repeated", text); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := rt.ExecutionCatalog()
	if err != nil {
		t.Fatal(err)
	}
	actual := map[key]quickjs.ExecutionSpan{}
	scripts := map[int]bool{}
	for _, s := range catalog {
		if s.Name != "bound:repeated" {
			continue
		}
		if s.ScriptID <= 0 || s.FunctionID <= 0 || s.Slot < 0 {
			t.Fatal("missing exact slot identity")
		}
		if _, dup := actual[id(s)]; dup {
			t.Fatal("duplicate actual compiled slot")
		}
		actual[id(s)] = s
		scripts[s.ScriptID] = true
	}
	if len(scripts) != 2 {
		t.Fatalf("expected two actual compiled scripts, got %d", len(scripts))
	}
	hits := map[key]bool{}
	for _, s := range observed {
		if s.Name != "bound:repeated" {
			continue
		}
		if want, ok := actual[id(s)]; !ok || want != s {
			t.Fatal("execution did not join its exact compiled slot")
		}
		hits[id(s)] = true
	}
	var a, b int
	for k, s := range actual {
		if s.Kind == "statement" && hits[k] && s.End > s.Start {
			switch strings.TrimSpace(text[s.Start:s.End]) {
			case `return "a";`:
				a++
			case `return "b";`:
				b++
			}
		}
	}
	if a != 1 || b != 1 {
		t.Fatalf("actual complementary returns a,b=%d,%d", a, b)
	}
}
