package gitx

import (
	"math/rand"
	"strings"
	"testing"
)

func TestIsText(t *testing.T) {
	noise := make([]byte, 9000)
	rand.New(rand.NewSource(1)).Read(noise)
	code := strings.Repeat("if (a) { b() }\n", 40)
	for name, x := range map[string]struct {
		in   string
		want bool
	}{
		"code":                 {code, true},
		"empty":                {"", true},
		"one NUL":              {"// \x00\n" + code, true},
		"NUL and a stray byte": {"// \x00\xff\n" + code, true},
		"noise":                {string(noise), false},
		"UTF-16":               {"a\x00b\x00c\x00", false},
	} {
		if got := IsText([]byte(x.in)); got != x.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
