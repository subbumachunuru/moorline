package lang

import (
	"strings"
	"testing"
)

func TestHideSecrets(t *testing.T) {
	t.Parallel()
	begin, end := "-----BEGIN RSA PRIVATE"+" KEY-----", "-----END RSA PRIVATE"+" KEY-----"
	row1, row2, last := "MIIEowIBAAKCAQEAx7Yk3m"+"QbPq9/Zt+8Lw", "u2Vn5Rk8Hs1Jd4Fg7Ty0Ui"+"3OpAsDfGhJkL", "Zx9c=="
	for name, x := range map[string]struct {
		text   string
		hidden []string
		kept   []string
	}{
		"key block":    {begin + "\n" + row1 + "\n" + row2 + "\n" + last + "\n" + end + "\nnext()", []string{row1, row2, last}, []string{"next()"}},
		"no end":       {"k = `" + begin + "\n" + row1 + "\n" + row2, []string{row1, row2}, []string{"k = `"}},
		"in strings":   {"k := \"" + begin + "\\n\" +\n\t\"" + row1 + "\\n\" +\n\t\"" + end + "\"", []string{row1}, nil},
		"on one line":  {"k = \"" + begin + "\\n" + row1 + "\\n" + last + "\\n" + end + "\"; f()", []string{row1, last}, []string{"; f()"}},
		"diff marks":   {"+" + begin + "\n+" + row1 + "\n+" + end, []string{row1}, nil},
		"yaml":         {"password: hunter2-prod-pass-9\nport: 80", []string{"hunter2-prod"}, []string{"password: ", "port: 80"}},
		"env":          {"export DB_PASSWORD=Xk29vLq8mZ\nHOST=x", []string{"Xk29vLq8mZ"}, []string{"HOST=x"}},
		"aws secret":   {"aws_secret_access_key = \"wJalrXUtnFEMI/K7MDENG/bPxRfiCY" + "abcdefgh\"", []string{"wJalr"}, []string{"aws_secret_access_key"}},
		"typed":        {"def f(password: str = \"s3cr3t-prod-pass-9\"):", []string{"s3cr3t"}, []string{"def f(password: str = "}},
		"cut off":      {"def f(host, password=\"s3cr3t-prod-pa…", []string{"s3cr3t"}, []string{"def f(host"}},
		"code is kept": {begin + "\nif (user.admin) {\n  deleteAll(users)\n}\n" + end, nil, []string{"if (user.admin) {", "deleteAll(users)"}},
		"plain code":   {"password = readPassword(prompt)\nsecret := cfg.Secret\ntoken: string\napiKey = opts.apiKey2\nerr_secret = \"Authentication was refused\"", nil, []string{"readPassword(prompt)", "cfg.Secret", "token: string", "opts.apiKey2", "Authentication was refused"}},
	} {
		got := HideSecrets(x.text)
		for _, h := range x.hidden {
			if strings.Contains(got, h) {
				t.Errorf("%s: %q was printed: %s", name, h, got)
			}
		}
		for _, k := range x.kept {
			if !strings.Contains(got, k) {
				t.Errorf("%s: %q was lost: %s", name, k, got)
			}
		}
		if strings.Count(got, "\n") != strings.Count(x.text, "\n") {
			t.Errorf("%s: line breaks changed: %q", name, got)
		}
		if again := HideSecrets(got); again != got {
			t.Errorf("%s: hiding twice differs: %q, %q", name, got, again)
		}
	}
}

func TestSignaturesHoldNoSecrets(t *testing.T) {
	t.Parallel()
	pass := "s3cr3t-prod" + "-pass-9"
	pad := strings.Repeat("a_long_parameter, ", 10)
	for file, src := range map[string]string{
		"a.py": "def connect(" + pad + "password=\"" + pass + "\"):\n    return 1\n",
		"a.go": "package a\n\nconst password = \"" + pass + "\"\n",
		"a.ts": "export function connect(password = '" + pass + "') { return 1 }\n",
	} {
		f := Parse(file, []byte(src))
		if len(f.Symbols) == 0 {
			t.Fatalf("%s: nothing found", file)
		}
		for _, s := range f.Symbols {
			if strings.Contains(s.Sig, "s3cr") {
				t.Errorf("%s: %s", file, s.Sig)
			}
		}
	}
}

func TestShowPathAndVisible(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"src/a b/ü日本.go": "src/a b/ü日本.go", "a\n## x": `"a\n## x"`, "a\u202eb": `"a\u202eb"`} {
		if got := ShowPath(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
	if got := Visible("\ta\r## b\x1b[2J ü"); got != "\ta␍## b␛[2J ü" {
		t.Errorf("%q", got)
	}
}
