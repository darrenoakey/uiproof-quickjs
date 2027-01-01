package quickjs_test

import (
	quickjs "github.com/darrenoakey/uiproof-quickjs"
	"testing"
)

// Directive statements are parsed before the ordinary statement-list path.
// Exercise a real async excerpt wrapper, nested IIFE and callback execution;
// all observed compiler slots must retain their exact source token intervals.
func TestNativeDirectivePrologueRetainsExactStatementSpan(t *testing.T) {
	for _, tc := range []struct {
		name, prologue string
		want           []string
	}{
		{"explicit", `"use strict";`, []string{`"use strict";`}},
		{"automatic semicolon", "\"use strict\"\n      \"secondary directive\"\n", []string{`"use strict"`, `"secondary directive"`}},
		{"string-start ordinary expression", `"use strict" + "not a directive";`, []string{`"use strict" + "not a directive";`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			excerpt := `    (() => {
      ` + tc.prologue + `
      function childA() { return "a"; }
      function childB() { return childA(); }
      function report() { scope.record(childB()); }
      scope.addEventListener("error", report);
    })();`
			script := `(function (scope) { with (scope) { return (async () => { ` + excerpt + "\n})(); } })"
			rt := quickjs.New(quickjs.WithDebugger())
			defer rt.Close()
			var observed []quickjs.ExecutionSpan
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(rt.SetExecutionObserver(func(s quickjs.ExecutionSpan) { observed = append(observed, s) }))
			scope, err := rt.Eval(`({recorded:[], listeners:{}, addEventListener:function(k,fn){this.listeners[k]=fn;}, record:function(v){this.recorded.push(v);}})`)
			must(err)
			make, err := rt.EvalFile("bound:"+excerpt, script)
			must(err)
			_, err = make.Call(scope)
			must(err)
			listeners, err := scope.Get("listeners")
			must(err)
			callback, err := listeners.Get("error")
			must(err)
			_, err = callback.Call()
			must(err)
			recorded, err := scope.Get("recorded")
			must(err)
			value, err := recorded.Index(0)
			must(err)
			if value.String() != "a" {
				t.Fatalf("callback actual result %s", value.String())
			}
			catalog, err := rt.ExecutionCatalog()
			must(err)
			type key struct{ script, fn, slot int }
			id := func(s quickjs.ExecutionSpan) key { return key{s.ScriptID, s.FunctionID, s.Slot} }
			catalogKeys := map[key]quickjs.ExecutionSpan{}
			seen := map[string]bool{}
			catalogSeen := map[string]bool{}
			for _, s := range catalog {
				if s.Name != "bound:"+excerpt {
					continue
				}
				checkDirectiveSpan(t, s, script)
				if _, ok := catalogKeys[id(s)]; ok {
					t.Fatal("duplicate exact slot")
				}
				catalogKeys[id(s)] = s
				if s.Kind == "statement" {
					catalogSeen[script[s.Start:s.End]] = true
				}
			}
			for _, s := range observed {
				if s.Kind == "unknown" && s.Name == "" {
					t.Fatal("unknown actual execution observation")
				}
				if s.Name != "bound:"+excerpt {
					continue
				}
				checkDirectiveSpan(t, s, script)
				if c, ok := catalogKeys[id(s)]; !ok || c != s {
					t.Fatal("actual event missing exact catalog slot")
				}
				if s.Kind == "statement" {
					seen[script[s.Start:s.End]] = true
				}
			}
			for _, w := range tc.want {
				if !catalogSeen[w] || !seen[w] {
					t.Fatalf("exact raw directive statement absent: %q", w)
				}
			}
		})
	}
}
func checkDirectiveSpan(t *testing.T, s quickjs.ExecutionSpan, text string) {
	t.Helper()
	if s.Text != text || s.ScriptID <= 0 || s.FunctionID <= 0 || s.Slot < 0 || s.FunctionStart < 0 || s.FunctionEnd <= s.FunctionStart || s.FunctionEnd > len(text) || s.Start < s.FunctionStart || s.End > s.FunctionEnd || (s.Kind == "continuation" && s.End != s.Start) || (s.Kind != "continuation" && s.End <= s.Start) {
		t.Fatalf("invalid actual compiler interval: %+v", s)
	}
}
