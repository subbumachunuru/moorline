package lang

import (
	"strings"
	"testing"
)

func TestMembers(t *testing.T) {
	for _, c := range []struct{ path, src, sym, want string }{
		{"a.go", "package a\ntype T struct { ID, Name string; n int }", "T", "ID Name n"},
		{"a.ts", "type S = 'open' | 'paid'", "S", "'open' 'paid'"},
		{"a.ts", "export interface O { id: string; readonly n?: number; nested: { deep: string } }", "O", "id n nested"},
		{"a.ts", "enum E { A = 1, B, C = 'x' }", "E", "A B C"},
		{"a.ts", "class C { private a: number = 1\n b?: string\n f(x: number) { let y: number } }", "C", "a b"},
		{"a.py", "class C(Base):\n    a: int = 1\n    b = {'x': 1}\n    def f(self):\n        z = 1\n", "C", "a b"},
		{"a.py", "class E(Enum):\n    OPEN = 1\n    PAID = 2\n", "E", "OPEN PAID"},
		{"A.java", "enum E { OPEN, PAID; }", "E", "OPEN PAID"},
		{"A.java", "class C { private final String id; int n = 1; void f() { int z; } }", "C", "id n"},
		{"a.kt", "data class O(val id: String, var n: Int)", "O", "id n"},
		{"a.kt", "enum class E { OPEN, PAID }", "E", "OPEN PAID"},
		{"a.cs", "class C { public int Size { get; set; } string id; }", "C", "Size id"},
		{"a.rs", "pub struct S { pub id: String, n: u8 }", "S", "id n"},
		{"a.rs", "enum E { Open, Paid(u8), Other { x: u8 } }", "E", "Open Paid Other"},
	} {
		if got := strings.Join(sym(t, Parse(c.path, []byte(c.src)), c.sym).Members, " "); got != c.want {
			t.Errorf("%s: %s\n got %s\nwant %s", c.path, c.src, got, c.want)
		}
	}
	f := Parse("a.go", []byte("package a\nconst (\n\tOpen S = iota\n\tPaid\n)\nconst (\n\tA = iota\n\tB\n)\nconst X = 1\nvar Y = 2\n"))
	for name, want := range map[string]string{"Open": "S", "Paid": "S", "A": "A", "B": "A", "X": "", "Y": ""} {
		if got := sym(t, f, name).Group; got != want {
			t.Errorf("group of %s = %q, want %q", name, got, want)
		}
	}
}
