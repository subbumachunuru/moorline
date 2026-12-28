package work

import (
	"strings"
	"testing"
)

const orderTS = `export type Status = 'open' | 'paid'
export interface Order { id: string; total: number; status: Status; items: number[] }
export function average(o: Order) {
  if (o.items.length === 0) return 0
  return o.total / o.items.length
}
export async function load(id: string) {
  try { return await fetchOrder(id) } catch (e) { report(e); throw e }
}
export function canRefund(user: { role: string }, o: Order) {
  if (user.role !== 'admin') return false
  return o.total >= 100
}
`

func orders() map[string]string {
	return map[string]string{
		"src/order.ts":      orderTS,
		"src/label.ts":      "import { Status } from './order'\nexport function label(s: Status) {\n  switch (s) {\n    case 'open': return 'Open'\n    case 'paid': return 'Paid'\n  }\n}\n",
		"src/page.ts":       "import { Order, average } from './order'\nexport function show(o: Order) { return o.total + average(o) }\n",
		"src/order.test.ts": "import { average, canRefund } from './order'\ntest('average', () => { average({id:'a',total:1,status:'open',items:[1]}) })\n",
		"README.md":         "Set SHOP_URL before you start.\n",
	}
}

// Every mistake here is one that a reviewer would want to hear about.
func TestMistakesAreSeen(t *testing.T) {
	t.Parallel()
	edit := func(a, b string) map[string]string {
		if !strings.Contains(orderTS, a) {
			t.Fatalf("the test looks for %q, which is not there", a)
		}
		return map[string]string{"src/order.ts": strings.Replace(orderTS, a, b, 1)}
	}
	test := orders()["src/order.test.ts"]
	cases := []struct {
		name string
		ch   map[string]string
		want string
	}{
		{"empty-list guard removed", edit("  if (o.items.length === 0) return 0\n", ""), "average: an early exit was removed: if o.items.length === 0"},
		{"boundary moved", edit(">= 100", "> 100"), "`o.total >= 100` is now `o.total > 100`"},
		{"permission check removed", edit("  if (user.role !== 'admin') return false\n", ""), "canRefund: an access check was removed"},
		{"error handling removed", edit("try { return await fetchOrder(id) } catch (e) { report(e); throw e }", "return await fetchOrder(id)"), "fetchOrder() can still fail"},
		{"error swallowed", edit("report(e); throw e", ""), "silently ignored"},
		{"await dropped", edit("return await fetchOrder", "return fetchOrder"), "fetchOrder() is no longer awaited"},
		{"new status, switch elsewhere", edit("'open' | 'paid'", "'open' | 'paid' | 'refunded'"), "Status gained refunded. This code handles the other values but not that: src/label.ts#label"},
		{"field removed, still used", edit("total: number; ", ""), "Order no longer has total, but it is still used by"},
		{"behaviour changed, no test changed", edit("o.total / o.items.length", "o.total * 2 / o.items.length"), "with no test changed or added: src/order.ts#average"},
		{"new function without a test", map[string]string{"src/order.ts": orderTS + "export function cancel(o: Order) {\n  if (o.status === 'paid') { throw new Error('paid') }\n  return { ...o, status: 'open' }\n}\n"}, "no test seems to reach: src/order.ts#cancel"},
		{"test skipped", map[string]string{"src/order.test.ts": strings.Replace(test, "test(", "test.skip(", 1)}, "a test is skipped"},
		{"test deleted", map[string]string{"src/order.test.ts": "import { average } from './order'\n"}, "1 test(s) were removed: average"},
		{"test file deleted", map[string]string{"src/order.test.ts": ""}, "1 test(s) were removed: average"},
		{"function removed, still used", map[string]string{"src/order.ts": strings.Replace(orderTS, "average", "mean", 1)}, "average was removed, but its name is still used by"},
		{"secret added", map[string]string{"src/key.ts": "export const key = 'AKIA" + "QYLPMN5HFIQR7XYZ'\n"}, "error src/key.ts:1: this looks like an AWS access key"},
		{"password added", map[string]string{"src/key.ts": "export const dbPassword = 'h7Kq" + "92mZpWx4'\n"}, "a password seems to be written into the file"},
		{"not awaited", map[string]string{"src/sync.ts": "import { load } from './order'\nexport async function sync(id: string) {\n  const x = 1\n  load(id)\n  return x\n}\n"}, "load() is asynchronous but not awaited"},
		{"setting nobody documents", map[string]string{"src/url.ts": "export const u = process.env.SHOP_TOKEN_URL\n"}, "SHOP_TOKEN_URL"},
		{"conflict markers", map[string]string{"notes.txt": "<<<<<<< HEAD\na\n=======\nb\n>>>>>>> other\n"}, "a merge conflict was left unresolved"},
		{"debugger", map[string]string{"src/d.ts": "export function d() {\n  debugger\n  return 1\n}\n"}, "a debugger stop"},
	}
	for _, c := range cases {
		r := newRepo(t, orders())
		r.write(c.ch)
		if got := r.check(); !strings.Contains(got, c.want) {
			t.Errorf("%s: want %q, got:\n%s", c.name, c.want, got)
		}
	}
}

// The other half of the job is to say nothing about ordinary work.
func TestOrdinaryChangesStayQuiet(t *testing.T) {
	t.Parallel()
	test := orders()["src/order.test.ts"] + "test('more', () => { canRefund({ role: 'admin' }, o) })\n"
	cases := []struct {
		name string
		ch   map[string]string
		omit string
	}{
		{"comment", map[string]string{"src/order.ts": "// Orders.\n" + orderTS}, " "},
		{"status handled everywhere", map[string]string{"src/order.ts": strings.Replace(orderTS, "'open' | 'paid'", "'open' | 'paid' | 'late'", 1),
			"src/label.ts": strings.Replace(orders()["src/label.ts"], "    case 'paid'", "    case 'late': return 'Late'\n    case 'paid'", 1)}, "gained"},
		{"field renamed everywhere", map[string]string{"src/order.ts": strings.ReplaceAll(orderTS, "total", "sum"), "src/page.ts": strings.ReplaceAll(orders()["src/page.ts"], "total", "sum")}, "no longer has"},
		{"test changed too", map[string]string{"src/order.ts": strings.Replace(orderTS, ">= 100", ">= 200", 1), "src/order.test.ts": test}, "no test"},
		{"documented setting", map[string]string{"src/url.ts": "export const u = process.env.SHOP_URL\n"}, "setting"},
		{"placeholder password", map[string]string{"src/key.ts": "export const dbPassword = 'your-password-here1'\nexport const apiKey = process.env.API_KEY_A\n"}, "written into"},
		{"said to be fine", map[string]string{"src/order.ts": strings.Replace(orderTS, "return o.total >= 100", "// moor:ignore the limit moved on purpose\n  return o.total > 100", 1)}, "is now"},
	}
	for _, c := range cases {
		r := newRepo(t, orders())
		r.write(c.ch)
		if got := r.check(); strings.Contains(got, c.omit) {
			t.Errorf("%s: should not say %q:\n%s", c.name, c.omit, got)
		}
	}
}

// A secret must never be repeated in a report, a log or a pull request.
func TestSecretsAreNotPrinted(t *testing.T) {
	t.Parallel()
	key := "AKIA" + "QYLPMN5HFIQR7XYZ"
	r := newRepo(t, orders())
	r.write(map[string]string{"src/key.ts": "export const key = '" + key + "'\n"})
	if got := r.check(); got == "" || strings.Contains(got, key[4:]) {
		t.Error("the key is in the report, or nothing is")
	}
}

func TestNewConstantInAGroup(t *testing.T) {
	t.Parallel()
	src := "package s\n\ntype State int\n\nconst (\n\tOpen State = iota\n\tPaid\n)\n"
	r := newRepo(t, map[string]string{"go.mod": "module x\n", "s/s.go": src,
		"s/name.go": "package s\n\nfunc Name(s State) string {\n\tswitch s {\n\tcase Open:\n\t\treturn \"open\"\n\tcase Paid:\n\t\treturn \"paid\"\n\t}\n\treturn \"\"\n}\n"})
	r.write(map[string]string{"s/s.go": strings.Replace(src, "\tPaid\n", "\tPaid\n\tLate\n", 1)})
	if got := r.check(); !strings.Contains(got, "State gained Late. This code handles the other values but not that: s/name.go#Name") {
		t.Error(got)
	}
}
