package engine

import "testing"

func TestParseVar(t *testing.T) {
	for id, want := range map[Var][3]string{
		`["a/b.go","(*T).f/block0","m[\"k\"] \u003c x"]`: {"a/b.go", "(*T).f/block0", `m["k"] < x`},
		"src/view.tsx:item.label":                        {"src/view.tsx", "", "item.label"},
		`src/a.ts:x ? "b.ts:c" : d`:                      {"src/a.ts", "", `x ? "b.ts:c" : d`},
		"a:b/c.ts:x":                                     {"a:b/c.ts", "", "x"},
		// The CLI's older format has the text only.
		"status":         {"", "", "status"},
		`m["a:b"]`:       {"", "", `m["a:b"]`},
		"x ? a : b":      {"", "", "x ? a : b"},
		"":               {"", "", ""},
		`["a.go","f"]`:   {"", "", `["a.go","f"]`},
		`["a.go","f",1]`: {"", "", `["a.go","f",1]`},
		`["a.go","f`:     {"", "", `["a.go","f`},
		`["","f","x"]`:   {"", "", `["","f","x"]`},
		"null":           {"", "", "null"},
		".ts:x":          {"", "", ".ts:x"},
		"a.ts:":          {"", "", "a.ts:"},
	} {
		file, scope, expression := ParseVar(id)
		if got := [3]string{file, scope, expression}; got != want {
			t.Errorf("ParseVar(%q) = %q, want %q", id, got, want)
		}
	}
}

// The parts of every ID that a scan gives are those of its expression.
func TestParseVarOfAScan(t *testing.T) {
	result := scanSources(t, map[string]string{
		"a.go":    goHeader + "type T struct{}\nfunc (*T) f(m map[string]string) {\n{\nx := m[\"a:b\"]\nlokyn.L(x)\n}\nlokyn.L(m[\"<&>\"])\n}\n",
		"b/c.ts":  "t(x ? y : z);\nt(m[\"a.ts:b\"]);\n",
		"b/d.tsx": "const e = <p>{t(item.label)}</p>;\n",
	})
	if len(result.Vars) != 5 {
		t.Fatalf("vars = %+v", result.Vars)
	}
	for _, v := range result.Vars {
		if file, scope, expression := ParseVar(v.Var); file != v.File || scope != v.Scope || expression != v.Expression {
			t.Errorf("ParseVar(%q) = %q, %q, %q, want %q, %q, %q", v.Var, file, scope, expression, v.File, v.Scope, v.Expression)
		}
	}
}
