package lang

import (
	"math/rand"
	"strings"
	"testing"
	"time"
)

func edits(path, old, cur string) []Edit {
	a, b := map[string][]byte{}, map[string][]byte{path: []byte(cur)}
	if old != "" {
		a[path] = []byte(old)
	}
	return NewVersions(a, b, nil).Edits(path)
}

func kinds(es []Edit) string {
	var out []string
	for _, e := range es {
		out = append(out, e.Kind)
	}
	return strings.Join(out, " ")
}

func TestEdits(t *testing.T) {
	cases := []struct{ name, path, old, cur, want string }{
		// Mistakes that must be seen, in each family of languages.
		{"guard, ts", "a.ts", "function f(o) {\n if (o.items.length === 0) return 0\n return o.total / o.items.length\n}", "function f(o) {\n return o.total / o.items.length\n}", "guard"},
		{"guard, go", "a.go", "package a\nfunc F(x []int) int {\n if len(x) == 0 {\n  return 0\n }\n return x[0]\n}", "package a\nfunc F(x []int) int {\n return x[0]\n}", "guard"},
		{"guard, py", "a.py", "def f(x):\n    if not x:\n        return None\n    return g(x)\n", "def f(x):\n    return g(x)\n", "guard"},
		{"guard, java", "A.java", "class A { int f(L x) { if (x == null) { throw new E(); } return x.n(); } }", "class A { int f(L x) { return x.n(); } }", "guard"},
		{"guard, kt", "a.kt", "fun f(x: L?): Int {\n if (x == null) return 0\n return x.n()\n}", "fun f(x: L?): Int {\n return x!!.n()\n}", "guard"},
		{"guard, rs", "a.rs", "fn f(x: &V) -> i32 { if x.is_empty() { return 0; } x[0] }", "fn f(x: &V) -> i32 { x[0] }", "guard"},
		{"guard, cs", "a.cs", "class A { int F(L x) { if (x == null) return 0; return x.N(); } }", "class A { int F(L x) { return x.N(); } }", "guard"},
		{"access", "a.ts", "function f(u, o) { if (u.role !== 'admin') return false\n return pay(u, o) }", "function f(u, o) { return pay(u, o) }", "access"},
		{"access check changed", "a.ts", "function f(u) { if (u.role !== 'admin') return false\n return pay(u) }", "function f(u) { if (u.role === 'guest') return false\n return pay(u) }", "access"},
		{"part of a condition", "a.ts", "function f(u, o) { if (o.open && u.isAdmin) { pay(u, o) } }", "function f(u, o) { if (o.open) { pay(u, o) } }", "access"},
		{"boundary", "a.ts", "function f(o) { return o.total >= 100 }", "function f(o) { return o.total > 100 }", "boundary"},
		{"equality", "a.py", "def f(a):\n    return a == 1\n", "def f(a):\n    return a != 1\n", "logic"},
		{"and to or", "a.go", "package a\nfunc F(a, b bool) bool { return a && b }", "package a\nfunc F(a, b bool) bool { return a || b }", "logic"},
		{"not dropped", "a.py", "def f(a):\n    if not a.ok:\n        go(a)\n", "def f(a):\n    if a.ok:\n        go(a)\n", "logic"},
		{"try removed", "a.ts", "async function f(i) { try { return await get(i) } catch (e) { report(e); throw e } }", "async function f(i) { return await get(i) }", "errors"},
		{"empty catch", "a.ts", "function f() { try { go() } catch (e) { log(e) } }", "function f() { try { go() } catch (e) {} }", "errors"},
		{"empty except", "a.py", "", "def f():\n    try:\n        go()\n    except Exception:\n        pass\n", "errors"},
		{"not passed on", "a.java", "class A { void f() { try { go(); } catch (E e) { throw new X(e); } } }", "class A { void f() { try { go(); } catch (E e) { log(e); } } }", "errors"},
		{"go error dropped", "a.go", "package a\nfunc F() error {\n a, err := g()\n if err != nil { return err }\n err = h(a)\n if err != nil { return err }\n return nil\n}", "package a\nfunc F() error {\n a, err := g()\n if err != nil { return err }\n err = h(a)\n return nil\n}", "errors"},
		{"await", "a.ts", "async function f(o) { await db.save(o)\n done() }", "async function f(o) { db.save(o)\n done() }", "await"},
		{"await in try", "a.ts", "async function f(o) { try { return await get(o) } catch (e) { log(e) } }", "async function f(o) { try { return get(o) } catch (e) { log(e) } }", "await"},
		{"cleanup", "a.go", "package a\nfunc F() { mu.Lock(); defer mu.Unlock(); g() }", "package a\nfunc F() { mu.Lock(); g() }", "cleanup"},
		{"same check left in another function", "a.ts", "function f(u) { if (!u.ok) return\n go(u) }\nfunction g(u) { if (!u.ok) return\n on(u) }", "function f(u) { go(u) }\nfunction g(u) { if (!u.ok) return\n on(u) }", "guard"},
		{"nothing else used it", "a.ts", "function f(a, b) { if (b.paused) { return }\n a.go() }", "function f(a, b) { a.go() }", "guard"},
		{"overload", "A.java", "class A { int f(int x) { return x; } int f(L x) { if (x == null) return 0; return x.n(); } }", "class A { int f(int x) { return x; } int f(L x) { return x.n(); } }", "guard"},
		{"check in a class body", "a.kt", "class A(val n: Int) {\n init { require(n >= 1) }\n fun f() = n\n}", "class A(val n: Int) {\n init { require(n > 1) }\n fun f() = n\n}", "boundary"},
		{"await on a value", "a.ts", "async function f(p) { const x = await p.y\n return x.z }", "async function f(p) { const x = p.y\n return x.z }", "await"},
		{"route handler", "a.js", "app.get('/x', (req, res) => {\n if (!req.user) return res.send(401)\n res.send(load(req.user, req.id))\n})", "app.get('/x', (req, res) => {\n res.send(load(req.user, req.id))\n})", "guard"},
		{"skip", "a.test.ts", "test('a', () => { expect(1) })", "test.skip('a', () => { expect(1) })", "test"},
		{"only", "a.test.ts", "it('a', () => { expect(1) })", "it.only('a', () => { expect(1) })", "test"},
		{"go skip", "a_test.go", "package a\nfunc TestA(t *testing.T) { t.Error() }", "package a\nfunc TestA(t *testing.T) { t.Skip(); t.Error() }", "test"},
		{"test removed", "a.test.ts", "test('a', () => { expect(1) })\ntest('b', () => { expect(1) })", "test('a', () => { expect(1) })", "test"},
		{"fewer assertions", "a_test.py", "def test_a():\n    assert f() == 1\n    assert g() == 2\n", "def test_a():\n    assert f() == 1\n", "test"},

		// Ordinary edits that must stay quiet.
		{"formatting", "a.ts", "function f(a) { if (a) return 1 }", "function f(a) {\n  // why\n  if (a)\n    return 1\n}", ""},
		{"guard turned around", "a.ts", "function f(x) { if (!x.ok) return\n go(x) }", "function f(x) { if (x.ok) { go(x) } }", ""},
		{"guard folded into return", "a.ts", "function f(u) { if (u.role !== 'admin') return false\n return u.active }", "function f(u) { return u.role === 'admin' && u.active }", ""},
		{"guard reworded", "a.ts", "function f(x) { if (x.length === 0) return\n go(x) }", "function f(x) { if (x.length < 1 || x.length === 0) return\n go(x) }", ""},
		{"guard moved to a helper", "a.ts", "function f(u) { if (u.role !== 'admin') throw new E()\n go(u) }", "function must(u) { if (u.role !== 'admin') throw new E() }\nfunction f(u) { must(u)\n go(u) }", ""},
		{"guard gone with its code", "a.ts", "function f(a, b) { if (!b.ready) return\n b.go()\n a.go() }", "function f(a) { a.go(1) }", ""},
		{"endless loop", "a.ts", "function f(a) { while (true) { if (a.ok()) { return } } }", "function f(a) { for (;;) { if (a.ok()) { return } } }", ""},
		{"stricter", "a.ts", "function f(a, b) { if (a.ok) { go(a) } }", "function f(a, b) { if (a.ok && b.ok) { go(a) } }", ""},
		{"== to ===", "a.ts", "function f(a) { return a == 1 }", "function f(a) { return a === 1 }", ""},
		{"rewritten", "a.ts", "function f(a) { return a > 1 }", "function f(a) { const list = load(a); for (const x of list) { if (x.a < 2) { out.push(x.b, x.c, x.d, 4) } } ; return out.map(y => y.z).filter(Boolean).slice(3, 9).concat(more(a, 7)) }", ""},
		{"explained empty catch", "a.ts", "", "function f() { try { go() } catch (e) { // fine: the file may be gone\n } }", ""},
		{"awaited together", "a.ts", "async function f() { await a()\n await b() }", "async function f() { await Promise.all([a(), b()]) }", ""},
		{"promise returned", "a.ts", "async function f() { return await a() }", "async function f() { return a() }", ""},
		{"try gone with the call", "a.ts", "function f() { try { risky() } catch (e) { log(e) }\n b() }", "function f() { b() }", ""},
		{"catch to .catch", "a.ts", "function f() { try { risky() } catch (e) { log(e) } }", "function f() { risky().catch(log) }", ""},
		{"with instead of close", "a.py", "def f():\n    x = open(p)\n    g(x)\n    x.close()\n", "def f():\n    with open(p) as x:\n        g(x)\n", ""},
		{"test renamed", "a.test.ts", "test('a', () => { expect(1) })", "test('b', () => { expect(1) })", ""},
		{"check widened", "a.ts", "function f(x) { if (x.length > 5) return\n go(x) }", "function f(x) { if (x.tooLong()) return\n go(x) }", ""},
		{"match arm", "a.rs", "fn f(a: &A, m: M) { match m { M::X if a.ok() => return, M::Y => go(a) } }", "fn f(a: &A, m: M) { match m { M::X => go(a), M::Y => go(a) } }", ""},
		{"not null in ts", "a.ts", "function f(a) { return g(a.b!) }", "function f(a) { return g(a.b) }", ""},
		{"optional import", "a.py", "", "try:\n    import x\nexcept ImportError:\n    pass\n", ""},
		{"stream skip", "A_test.java", "", "class ATest { @Test void a() { in.skip(3); assertTrue(x); } }", ""},
		{"python ternary", "a.py", "def f(a):\n    x = 1 if a else 2\n    return x\n", "def f(a):\n    return 1\n", ""},
		{"generics", "A.java", "class A { Map<String, List<X>> f() { return a; } }", "class A { Map<String, Set<X>> f() { return a; } }", ""},
	}
	for _, c := range cases {
		es := edits(c.path, c.old, c.cur)
		if got := kinds(es); got != c.want {
			t.Errorf("%s: got %q, want %q\n%+v", c.name, got, c.want, es)
		}
	}
	// Moved to another file in the same change.
	old := "function f(u) { if (u.role !== 'admin') throw new E()\n go(u) }"
	v := NewVersions(map[string][]byte{"a.ts": []byte(old)}, map[string][]byte{"a.ts": []byte("function f(u) { must(u)\n go(u) }"),
		"b.ts": []byte("export function must(u) { if (u.role !== 'admin') throw new E() }")}, nil)
	if es := v.Edits("a.ts"); len(es) > 0 {
		t.Errorf("a check that moved to another file was reported: %+v", es)
	}
}

func TestQuestions(t *testing.T) {
	cases := []struct{ name, path, src, want string }{
		{"zero", "a.ts", "function f(o) { return o.total / o.items.length }", "zero"},
		{"zero, tested", "a.ts", "function f(o) { if (!o.items.length) return 0\n return o.total / o.items.length }", ""},
		{"zero, constant", "a.go", "package a\nfunc F(n int) int { return n/2 + n/SIZE }", ""},
		{"zero, go len", "a.go", "package a\nfunc F(x []int) int { return sum(x) / len(x) }", "zero"},
		{"path, not division", "a.py", "def f(base):\n    return base_dir / name\n", ""},
		{"empty", "a.py", "def f(rows):\n    return rows[0]\n", "none"},
		{"nothing found", "a.ts", "function f(l) { return l.find(x => x.ok).name }", "nothing is found"},
		{"json", "a.ts", "function f(s) { return JSON.parse(s) }", "not valid"},
		{"json, handled", "a.ts", "function f(s) { try { return JSON.parse(s) } catch (e) { return null } }", ""},
		{"timeout", "a.ts", "async function f(u) { return fetch(u) }", "time limit"},
		{"timeout, set", "a.py", "def f(u):\n    return requests.get(u, timeout=3)\n", ""},
		{"sql", "a.ts", "function f(id) { return q(`SELECT * FROM t WHERE id = ${id}`) }", "user typed"},
		{"sql, safe", "a.ts", "function f(id) { return q('SELECT * FROM t WHERE id = $1', [id]) }", ""},
		{"two writes", "a.ts", "async function f(a) { await orders.save(a)\n await stock.update(a) }", "left behind"},
		{"two writes, tx", "a.ts", "async function f(a) { await transaction(async () => { await orders.save(a)\n await stock.update(a) }) }", ""},
		{"await in loop", "a.ts", "async function f(l) { for (const x of l) { await go(x) } }", "thousands"},
		{"absent", "a.ts", "function f(u?: User) { return u.name }", "absent"},
		{"absent, tested", "a.ts", "function f(u?: User) { if (!u) return ''\n return u.name }", ""},
		{"absent, kotlin", "a.kt", "fun f(u: User?) = u.name", "absent"},
		{"plain", "a.ts", "function f(a, b) { return a + b }", ""},
	}
	for _, c := range cases {
		qs := Questions(c.path, []byte(c.src), nil)
		all := ""
		for _, q := range qs {
			all += q.Text + "\n"
		}
		if (c.want == "") != (all == "") || !strings.Contains(all, c.want) {
			t.Errorf("%s: want %q, got %q", c.name, c.want, all)
		}
	}
}

func TestCompatible(t *testing.T) {
	for _, c := range []struct {
		path, old, cur string
		want           bool
	}{
		{"a.ts", "function f(a: number) { }", "function f(a: number, b?: string) { }", true},
		{"a.ts", "function f(a: number) { }", "function f(a: number, b = 1): void { }", true},
		{"a.ts", "function f(a: number) { }", "function f(a: number, b: string) { }", false},
		{"a.ts", "function f(a: number) { }", "function f(a: string) { }", false},
		{"a.ts", "function f(a?: number) { }", "function f(a: number) { }", false},
		{"a.ts", "function f(a: number): number { }", "function f(a: number): string { }", false},
		{"a.ts", "function f(a) { }", "async function f(a) { }", false},
		{"a.ts", "function f(a, b) { }", "function f(b, a) { }", false},
		{"a.py", "def f(a, b=1):\n    pass\n", "def f(a: int, b: int = 1, *, c: str = '') -> None:\n    pass\n", true},
		{"a.py", "def f(a, b=1):\n    pass\n", "def f(a, b):\n    pass\n", false},
		{"a.go", "package a\nfunc F(a int) {}", "package a\nfunc F(a int, o ...Option) {}", true},
		{"a.go", "package a\nfunc F(a int) {}", "package a\nfunc F(a int) error {}", false},
		{"a.go", "package a\nfunc (t *T) F(a int) {}", "package a\nfunc (t *T) F(a string) {}", false},
		{"a.kt", "fun f(a: Int) = 1", "fun f(a: Int, b: Int = 2) = 1", true},
		{"A.java", "class A { int f(int a) { } }", "class A { int f(int a, int b) { } }", false},
	} {
		v := NewVersions(map[string][]byte{c.path: []byte(c.old)}, map[string][]byte{c.path: []byte(c.cur)}, nil)
		sym := "f"
		switch c.path {
		case "a.go":
			if sym = "F"; strings.Contains(c.old, "*T") {
				sym = "T.F"
			}
		case "A.java":
			sym = "A.f"
		}
		if got := v.Compatible(c.path, sym); got != c.want {
			t.Errorf("%s -> %s: %v", c.old, c.cur, got)
		}
	}
}

// Half-typed files are normal while an agent edits, and generated ones can be
// huge. Neither may crash or hang the comparison.
func TestEditsSurviveAnything(t *testing.T) {
	samples := map[string]string{
		"a.go":   "package a\nfunc (r *T) F(x []int) (int, error) {\n if len(x) == 0 || !ok {\n  return 0, nil\n }\n for i := range x { go f(x[i]) }\n v, err := g(x[0] / n)\n if err != nil { return 0, err }\n return v, nil\n}",
		"a.ts":   "type S = 'a' | 'b'\nclass C { f(x?: T): P { try { return await g(x!) } catch (e) { } if (!x || x.y >= 3) { return } JSON.parse(`${x}`) } }\napp.get('/x', async (q) => { await a.b(q[0]); })",
		"a.py":   "class C(Enum):\n    A = 1\ndef f(x: int | None = None, *a, **k) -> int:\n    if not x and a[-1]:\n        return 1\n    try:\n        x = g(x) / y\n    except (A, B):\n        pass\n",
		"a.rs":   "impl<T> S<T> { fn f(&self) -> R { match x { A::B if x.y() => return, _ => {} } if a { return Err(b) } c.unwrap() } }",
		"A.java": "enum E { A { int f() { return 1; } }, B; } class C<T> { @Test int f(T x) { if (x == null) throw new E(); return x.y(); } int f() { } }",
		"a.kt":   "data class A(val x: Int?) { init { require(x >= 1) } fun f(a: B? = null) = when (a) { null -> 1 else -> a.b } }",
		"a.cs":   "class A { public int B { get; set; } async Task F(int a = 1) { if (a < 2) return; await G(); using (var x = y) { } } }",
	}
	for p, s := range samples {
		for i := 0; i <= len(s); i++ {
			for _, cut := range []string{s[:i], s[i:]} {
				both := func(a, b string) {
					v := NewVersions(map[string][]byte{p: []byte(a)}, map[string][]byte{p: []byte(b)}, nil)
					v.Edits(p)
					for _, y := range v.cur[p].file.Symbols {
						v.Compatible(p, y.Qual())
						Handled(p, []byte(b), y.Qual())
					}
				}
				both(s, cut)
				both(cut, s)
				Questions(p, []byte(cut), nil)
			}
		}
	}
	n := 20000
	for _, big := range []string{
		"function f() {" + strings.Repeat("if (a) { return }\n", n) + "}",
		"function f() {" + strings.Repeat("if (a", n),
		strings.Repeat("class A { f() { return 1 }\n", n/4),
		"function f(x) { return " + strings.Repeat("x.find(", n),
		strings.Repeat("function f() { return 1 }\n", n/4),
		"f(" + strings.Repeat("for (", n),
		strings.Repeat("try { a() } catch (e) { b() }\n", n),
	} {
		for _, p := range []string{"a.ts", "a.py", "a.kt"} {
			start := time.Now()
			old := strings.Replace(big, "a", "b", 1) + " z"
			NewVersions(map[string][]byte{p: []byte(old)}, map[string][]byte{p: []byte(big)}, nil).Edits(p)
			Questions(p, []byte(big), nil)
			if d := time.Since(start); d > slow*3*time.Second {
				t.Errorf("%s: %s... took %v", p, big[:30], d)
			}
		}
	}
}

// A key on a changed line must not reach a message, even one that quotes
// the line for another reason.
func TestEditsDoNotQuoteSecrets(t *testing.T) {
	key := "sk-ant-api03-" + "Ab1CdEf2GhIjKlMnOpQrStUvWx"
	for _, c := range [][2]string{
		{`function f(req) { if (req.role !== "x") { return false } return true }`, `function f(req) { if (req.role !== "` + key + `") { return false } return true }`},
		{`function f(k) { return k != "` + key + `" }`, `function f(k) { return k == "` + key + `" }`},
		{`function f(k) { if (k.ok && k.v != "` + key + `") { go() } }`, `function f(k) { if (k.ok) { go() } }`},
	} {
		es := edits("a.ts", c[0], c[1])
		if len(es) == 0 {
			t.Errorf("nothing seen in %s", c[1])
		}
		for _, e := range es {
			if strings.Contains(e.Text, "Ab1CdEf2") {
				t.Errorf("the key is quoted: %s", e.Text)
			}
		}
	}
}

func TestNarrowedErrorCheckIsStillACheck(t *testing.T) {
	old := "package a\n\nfunc Load() error {\n\terr := f()\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n"
	for _, cond := range []string{"err != nil && !errors.Is(err, fs.ErrNotExist)", "err != nil || x == nil"} {
		if es := edits("a.go", old, strings.Replace(old, "err != nil", cond, 1)); strings.Contains(kinds(es), "errors") {
			t.Errorf("%s: %v", cond, es)
		}
	}
	gone := strings.Replace(old, "\tif err != nil {\n\t\treturn err\n\t}\n", "", 1)
	if es := edits("a.go", old, gone); !strings.Contains(kinds(es), "errors") {
		t.Errorf("a removed check went unseen: %v", es)
	}
}

// A removed check is reported where it was, not at the top of the function.
func TestRemovedGuardPointsAtItsLine(t *testing.T) {
	old := "export function f(o) {\n  const a = 1\n  const b = 2\n  if (o.items.length === 0) return 0\n  return o.total / o.items.length\n}\n"
	es := edits("a.ts", old, strings.Replace(old, "  if (o.items.length === 0) return 0\n", "", 1))
	if len(es) != 1 || es[0].Kind != "guard" || es[0].Line != 4 {
		t.Errorf("%+v", es)
	}
}

// Questions must stay linear: generated code can have huge functions.
func TestQuestionsOnLongFunctions(t *testing.T) {
	var b strings.Builder
	b.WriteString("function f(a, b, items) {\n  if (!b || !items.length) return 0\n")
	for i := 0; i < 8000; i++ {
		b.WriteString("  x = a / b + items[0] / c" + strings.Repeat("z", i%7) + "\n")
	}
	b.WriteString("}\n")
	start := time.Now()
	Questions("a.js", []byte(b.String()), nil)
	if d := time.Since(start); d > slow*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestHalfTypedGoVar(t *testing.T) {
	for _, s := range []string{"package a\nvar x, y = [](\n", "package a\nvar (\n x = [](\n", "package a\nconst x, y = (\n"} {
		read("a.go", []byte(s))
		Questions("a.go", []byte(s), nil)
	}
}

func TestClosingsAgreesWithClosing(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewSource(1))
	for n := 0; n < 3000; n++ {
		toks := make([]token, rnd.Intn(14))
		for i := range toks {
			toks[i] = token{kind: tPunct, text: []string{"(", ")", "[", "}", "{", ",", "x"}[rnd.Intn(7)]}
			if toks[i].text == "x" {
				toks[i].kind = tIdent
			}
		}
		for i, got := range closings(toks) {
			if want := closing(toks, i); got != want {
				t.Fatalf("%v at %d: %d, want %d", toks, i, got, want)
			}
		}
	}
}
