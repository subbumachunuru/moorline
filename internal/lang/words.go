package lang

import (
	"strings"
	"unicode"
)

var stop = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an and are as at be been but by can could did do does for from get got had has have
		he her his how i if in into is it its just let like make me more my need needs no not of on one or our out
		please she should so some that the their them then there these they this to too up us use used using want was
		we were what when where which while who why will with would you your also via any all during after before again instead still only than very about over under between
		func function return const var string int bool nil null true false self err error new type struct class def
		import package public private static void final export default async await val fun impl pub mut`) {
		stop[w] = true
	}
}

// Words splits text and identifiers into lowercase stems: "getUserIDs"
// becomes "user" and "id".
func Words(s string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) >= 2 && len(cur) <= 40 {
			w := strings.ToLower(string(cur))
			if !stop[w] {
				if w = Stem(w); len(w) >= 2 && !stop[w] {
					out = append(out, w)
				}
			}
		}
		cur = cur[:0]
	}
	rs := []rune(s)
	for i, r := range rs {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if len(cur) > 0 {
			prev := cur[len(cur)-1]
			next := rune(0)
			if i+1 < len(rs) {
				next = rs[i+1]
			}
			lowerToUpper := unicode.IsUpper(r) && !unicode.IsUpper(prev)
			acronymEnd := unicode.IsUpper(r) && unicode.IsUpper(prev) && unicode.IsLower(next) &&
				!(next == 's' && (i+2 >= len(rs) || !unicode.IsLower(rs[i+2])))
			digitEdge := unicode.IsDigit(r) != unicode.IsDigit(prev)
			if lowerToUpper || acronymEnd || digitEdge {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return out
}

// Stem folds common English endings so "refunded" and "refunds" meet.
func Stem(w string) string {
	if len(w) < 4 {
		return strings.TrimSuffix(w, "s")
	}
	switch {
	case strings.HasSuffix(w, "ies") && len(w) > 4:
		w = w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "sses"), strings.HasSuffix(w, "shes"), strings.HasSuffix(w, "ches"), strings.HasSuffix(w, "xes"):
		w = w[:len(w)-2]
	case strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") && !strings.HasSuffix(w, "is"):
		w = w[:len(w)-1]
	}
	for _, suf := range []string{"ing", "ed"} {
		if strings.HasSuffix(w, suf) && len(w)-len(suf) >= 3 && strings.ContainsAny(w[:len(w)-len(suf)], "aeiouy") {
			w = w[:len(w)-len(suf)]
			if n := len(w); w[n-1] == w[n-2] && !strings.ContainsRune("lsz", rune(w[n-1])) {
				w = w[:n-1]
			}
			break
		}
	}
	if strings.HasSuffix(w, "ll") {
		return w[:len(w)-1] // "cancelled" and "cancel", "install" and "installed"
	}
	if len(w) > 4 {
		w = strings.TrimSuffix(w, "e")
	}
	return w
}
