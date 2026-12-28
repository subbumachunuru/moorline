package work

import (
	"strings"
	"testing"
)

func TestPlan(t *testing.T) {
	t.Parallel()
	r := newRepo(t, orders())
	r.commit("Fix refund of an order that was paid twice", map[string]string{"src/order.ts": orderTS + "export const version = 2\n"})
	r.commit("fix typo in order docs", map[string]string{"src/order.ts": orderTS + "export const version = 3\n"})
	r.git("checkout", "-q", "-b", "other")
	r.commit("Order limits", map[string]string{"src/order.ts": strings.Replace(orderTS, "100", "50", 1)})
	r.git("checkout", "-q", "main")

	text := r.open().Plan("refund an order").Text()
	for _, want := range []string{
		"src/order.ts#canRefund",
		"stops early if: user.role !== 'admin'",
		"Status (src/order.ts): open, paid",
		"Fix refund of an order that was paid twice",
		"is the money moved once?",
		"src/order.test.ts",
		"branch other: src/order.ts",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "typo") {
		t.Error("a typo is not a bug to bring back")
	}
	if text := r.open().Plan("zebra quokka").Text(); !strings.Contains(text, "No existing code matches") || !strings.Contains(text, "very many") {
		t.Error(text)
	}
}

func TestMovedFileIsComparedWithItsOldVersion(t *testing.T) {
	t.Parallel()
	r := newRepo(t, orders())
	r.write(map[string]string{"src/order.ts": "", "src/shop/order.ts": strings.Replace(orderTS, "  if (user.role !== 'admin') return false\n", "", 1)})
	got := r.check()
	if !strings.Contains(got, "src/shop/order.ts:11: canRefund: an access check was removed") {
		t.Error(got)
	}
	if strings.Contains(got, "average: ") || strings.Contains(got, "no test seems to reach: src/shop/order.ts#load") {
		t.Error("treated unchanged code as new:\n" + got)
	}
}
