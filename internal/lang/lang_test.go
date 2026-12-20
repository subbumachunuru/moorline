package lang

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func names(f *File) []string {
	var out []string
	for i := range f.Symbols {
		out = append(out, f.Symbols[i].Kind+" "+f.Symbols[i].Qual())
	}
	return out
}

func sym(t *testing.T, f *File, q string) *Symbol {
	t.Helper()
	for i := range f.Symbols {
		if f.Symbols[i].Qual() == q {
			return &f.Symbols[i]
		}
	}
	t.Fatalf("%s: no symbol %s in %v", f.Path, q, names(f))
	return nil
}

func TestSymbols(t *testing.T) {
	cases := []struct {
		path, src string
		want      []string
	}{
		{"a.go", `package a
// Cart holds items.
type Cart struct{ n int }
type Store interface { Get(id string) error }
const Max = 3
func New() *Cart { return &Cart{} }
func (c *Cart) Add(n int) { c.n += n }
func (l List[T]) Len() int { return 0 }
`, []string{"type Cart", "type Store", "var Max", "func New", "method Cart.Add", "method List.Len"}},
		{"a.ts", `import { x } from './x'
export interface Item { id: string; price: number }
type Id = string | { raw: string }
enum Color { Red, Green }
export const total = (items: Item[]): number => {
  return items.reduce((a, b) => a + b.price, 0)
}
const LIMIT = 5
const useThing = useCallback(async () => { go() }, [])
export default async function load(id: Id): Promise<{ ok: boolean }> { return { ok: true } }
export abstract class Cart<T> extends Base {
  private items: Item[] = []
  static #secret = 1
  constructor(private readonly repo: Repo) { super() }
  get size() { return this.items.length }
  async add(item: Item): Promise<void> { if (a) { b() } }
  onClick = (e: Event) => { this.add(e) }
  abstract name(): string
}
const re = /[/"']+/g, after = 1
function last() {}
`, []string{"type Item", "type Id", "type Color", "func total", "var LIMIT", "func useThing", "func load", "class Cart",
			"method Cart.constructor", "method Cart.size", "method Cart.add", "method Cart.onClick", "method Cart.name", "var re", "func last"}},
		{"a.jsx", "export const App = memo(function App({ a }) {\n  return <div className=\"x\">{`hi ${a ? `n${b}` : '}'}`}</div>\n})\nexport function Two() { return <A /> }\n",
			[]string{"func App", "func Two"}},
		{"a.py", `"""doc"""
import os
LIMIT: int = 3
@decorator(a=1)
def top(a,
        b=")"):
    """Adds things."""
    def inner(): pass
    return a

class Cart(Base):
    """A cart."""
    size = 0
    def add(self, n):
        if n:

            self.n = n
    @property
    async def total(self): return 1
    class Meta:
        def x(self): pass
# trailing
def last(): return """
def not_me(): pass
"""
`, []string{"var LIMIT", "func top", "class Cart", "method Cart.add", "method Cart.total", "class Cart.Meta", "method Cart.Meta.x", "func last"}},
		{"A.java", `package com.shop;
import com.shop.db.Repo;
@Service("x")
public class Cart<T extends Item> implements Thing {
  private final Map<String, List<Item>> items = new HashMap<>() {{ put("a", null); }};
  public Cart(Repo repo) { this.repo = repo; }
  @Override public <R> List<R> all(Map<String, R> m) throws IOException { return null; }
  abstract void nothing();
  enum Kind { A, B }
}
interface Port { void send(String s); }
record Point(int x, int y) {}
`, []string{"class Cart", "method Cart.Cart", "method Cart.all", "method Cart.nothing", "class Cart.Kind", "class Port", "method Port.send", "class Point"}},
		{"a.kt", `package com.shop
import com.shop.db.Repo
data class Item(val id: String, val price: Int)
sealed interface State
class Cart(private val repo: Repo) : Base() {
    private val items = mutableListOf<Item>()
    val size: Int
        get() = items.size
    fun add(item: Item): Boolean { return repo.save(item) }
    suspend fun total() = items.sumOf { it.price }
    companion object {
        fun empty() = Cart(Repo())
    }
}
fun <T> List<T>.second(): T = this[1]
fun main() { println("${"$"}{x}") }
`, []string{"class Item", "class State", "class Cart", "method Cart.add", "method Cart.total", "method Cart.empty", "method List.second", "func main"}},
		{"a.cs", `using System;
namespace Shop.Core {
  [Serializable]
  public class Cart : ICart {
    private readonly Repo _repo;
    public int Size { get; private set; }
    public string Name => _repo.Name;
    public Cart(Repo repo) : base(repo) { _repo = repo; }
    public async Task<List<T>> All<T>(int n) where T : class { return null; }
    public int One() => 1;
    string path = @"c:\";
  }
  public enum Kind { A, B }
}
`, []string{"class Cart", "method Cart.Cart", "method Cart.All", "method Cart.One", "type Kind"}},
		{"a.rs", `use crate::db::Repo;
#[derive(Debug)]
pub struct Cart<'a> { name: &'a str, c: char }
enum Kind { A, B(i32) }
const MAX: usize = 3;
pub(crate) fn new<'a>(c: char) -> Cart<'a> { let x = 'x'; let y = '\''; todo!() }
impl<'a> Cart<'a> {
    pub fn add(&mut self, n: i32) -> Result<(), Error> { Ok(()) }
}
impl<T> fmt::Display for Wrapper<T> { fn fmt(&self) {} }
trait Port { fn send(&self); fn both(&self) { } }
mod tests { fn inside() {} }
`, []string{"type Cart", "type Kind", "var MAX", "func new", "method Cart.add", "method Wrapper.fmt", "type Port", "method Port.send", "method Port.both", "func inside"}},
	}
	for _, c := range cases {
		if got := names(Parse(c.path, []byte(c.src))); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s\n got %v\nwant %v", c.path, got, c.want)
		}
	}
}

func TestFingerprints(t *testing.T) {
	cases := []struct{ path, name, base, format, body, sig string }{
		{"a.go", "F",
			"package a\nfunc F(a int) int { return g(a, 1) }",
			"package a\n\n// New comment.\nfunc F(a int) int {\n\t// why\n\treturn g(\n\t\ta,\n\t\t1,\n\t)\n}",
			"package a\nfunc F(a int) int { return g(a, 2) }",
			"package a\nfunc F(a, b int) int { return g(a, 1) }"},
		{"a.ts", "f",
			"function f(a: A) { return g(a, 'x') }",
			"/** doc */\nfunction f(\n  a: A,\n) {\n  return g(a, 'x') // why\n}",
			"function f(a: A) { return g(a, 'y') }",
			"function f(a?: A) { return g(a, 'x') }"},
		{"a.py", "f",
			"def f(a):\n    return g(a)\n",
			"# c\ndef f(\n    a,\n):\n\n    # why\n    return g(a)\n",
			"def f(a):\n    return h(a)\n",
			"def f(a, b):\n    return g(a)\n"},
	}
	for _, c := range cases {
		get := func(src string) *Symbol { return sym(t, Parse(c.path, []byte(src)), c.name) }
		base := get(c.base)
		if s := get(c.format); s.SigHash != base.SigHash || s.BodyHash != base.BodyHash {
			t.Errorf("%s: formatting and comments changed the fingerprint", c.path)
		}
		if s := get(c.body); s.SigHash != base.SigHash || s.BodyHash == base.BodyHash {
			t.Errorf("%s: a body change must change only the body hash", c.path)
		}
		if s := get(c.sig); s.SigHash == base.SigHash {
			t.Errorf("%s: a signature change was missed", c.path)
		}
	}
}

func TestClassHashLeavesOutMethods(t *testing.T) {
	a := sym(t, Parse("a.ts", []byte("class C { n = 1\n f() { return 1 }\n}")), "C")
	b := sym(t, Parse("a.ts", []byte("class C { n = 1\n f() { return 2 }\n}")), "C")
	c := sym(t, Parse("a.ts", []byte("class C { n = 2\n f() { return 1 }\n}")), "C")
	if a.BodyHash != b.BodyHash || a.BodyHash == c.BodyHash {
		t.Error("a class hash must cover its fields but not its methods")
	}
}

func TestTypedRefs(t *testing.T) {
	cases := []struct {
		path, src, in string
		want          Ref
	}{
		{"a.go", "package a\nfunc (c *Cart) F(r *db.Repo) { c.Add(1); r.Save() }", "Cart.F", Ref{"Cart", "Add"}},
		{"a.go", "package a\nfunc F() { r := &Repo{}; r.Save() }", "F", Ref{"Repo", "Save"}},
		{"a.ts", "function f(r: Repo) { r.save() }", "f", Ref{"Repo", "save"}},
		{"a.ts", "class C { constructor(private repo: Repo) {}\n f() { this.repo.save() } }", "C.f", Ref{"Repo", "save"}},
		{"A.java", "class C { Repo repo; void f() { repo.save(); } }", "C.f", Ref{"Repo", "save"}},
		{"a.py", "def f():\n    r = Repo()\n    r.save()\n", "f", Ref{"Repo", "save"}},
	}
	for _, c := range cases {
		s := sym(t, Parse(c.path, []byte(c.src)), c.in)
		found := false
		for _, r := range s.Refs {
			found = found || r == c.want
		}
		if !found {
			t.Errorf("%s: want %v in %v", c.path, c.want, s.Refs)
		}
	}
}

func TestDocsAndLines(t *testing.T) {
	f := Parse("a.ts", []byte("\n/**\n * Adds an item.\n */\nexport function add() {\n  go()\n}\n"))
	if s := sym(t, f, "add"); s.Doc != "Adds an item." || s.Line != 5 || s.End != 7 || s.Sig != "export function add()" {
		t.Errorf("got %+v", s)
	}
	f = Parse("a.py", []byte("def add():\n    \"\"\"Adds an item.\"\"\"\n    go()\n"))
	if s := sym(t, f, "add"); s.Doc != "Adds an item." || s.End != 3 {
		t.Errorf("got %+v", s)
	}
}

func TestSimilarity(t *testing.T) {
	body := `(items) { let out = []; for (const x of items) { if (x.ok && x.price > 10) { out.push({ id: x.id, price: x.price * 1.2 }) } } return out.sort((a, b) => a.id - b.id) }`
	f := Parse("a.js", []byte("function one"+body+"\nfunction two"+body+"\nfunction other(a) { while (a.next()) { const r = a.read(); if (!r) break; console.log(r.name, r.size, r.kind); total += r.size; flush(total, r) } return total }"))
	a, b, c := sym(t, f, "one"), sym(t, f, "two"), sym(t, f, "other")
	if v := Similarity(a, b); v != 1 {
		t.Errorf("a renamed copy should score 1, got %v", v)
	}
	if v := Similarity(a, c); v > 0.3 {
		t.Errorf("different code scored %v", v)
	}
}

func TestWords(t *testing.T) {
	for in, want := range map[string]string{
		"getUserIDs":                 "user id",
		"HTTPServerError refunds":    "http server refund",
		"chargebacks_per_day":        "chargeback per day",
		"cancel cancelled install":   "cancel cancel instal",
		"Let users cancel the order": "user cancel order",
		"stopped running cache":      "stop run cach",
	} {
		if got := strings.Join(Words(in), " "); got != want {
			t.Errorf("Words(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDetectAndIsTest(t *testing.T) {
	for p, want := range map[string]string{"a/b.tsx": "ts", "node_modules/x.js": "", "x.min.js": "", "README.md": "text", "Dockerfile": "text", "a.png": "", "go.sum": ""} {
		if got := Detect(p); got != want {
			t.Errorf("Detect(%s) = %q, want %q", p, got, want)
		}
	}
	for p, want := range map[string]bool{"a_test.go": true, "src/a.spec.ts": true, "tests/x.py": true, "CartTest.java": true, "latest.go": false, "contest.py": false, "src/Commit.java": false} {
		if got := IsTest(p); got != want {
			t.Errorf("IsTest(%s) = %v", p, got)
		}
	}
}

func TestNastyInputIsNotSlow(t *testing.T) {
	for _, s := range []string{"class A{", "class A:\n ", "<", "(", "{", "`${", "a<", "fun a<", "impl<", "x = (", "a=>", "'", "/*", "@a(", "// c\nfunction f(){}\n", "const a = b<c, d>(e)\n", "class A { void f() { } }\n", "fn f() {}\n"} {
		src := []byte(strings.Repeat(s, 100_000/len(s)))
		for _, p := range []string{"a.go", "a.ts", "a.py", "A.java", "a.kt", "a.cs", "a.rs"} {
			start := time.Now()
			Parse(p, src)
			if d := time.Since(start); d > slow*5*time.Second {
				t.Errorf("%s: %q repeated took %v", p, s, d)
			}
		}
	}
}

// Broken or hostile input may lose symbols but must never crash or hang.
func FuzzParse(f *testing.F) {
	for _, s := range []string{"", "{{{", "class A { f( }", "`${`${", "'\\", "def f(\n", "impl<", "fn <<", "/*", "a => {", "\"\"\"", "@x.", "#[", "class", "fun .", "\xff\xfe{"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, p := range []string{"a.go", "a.ts", "a.py", "A.java", "a.kt", "a.cs", "a.rs"} {
			for _, x := range Parse(p, []byte(s)).Symbols {
				if x.Line < 1 || x.End < x.Line {
					t.Fatalf("%s: bad lines in %+v", p, x)
				}
			}
		}
	})
}
