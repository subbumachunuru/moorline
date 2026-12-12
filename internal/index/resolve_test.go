package index

import (
	"sort"
	"strings"
	"testing"

	"github.com/subbumachunuru/moorline/internal/lang"
)

// uses builds an index from sources and lists who uses a symbol.
func uses(t *testing.T, files map[string]string, target string) string {
	t.Helper()
	var fs []*lang.File
	for p, s := range files {
		fs = append(fs, lang.Parse(p, []byte(s)))
	}
	ix := Build(fs, NewHistory(nil), ModuleMap(fs, func(p string) ([]byte, error) { return []byte(files[p]), nil }))
	for i := range ix.Syms {
		if ix.ID(i) != target {
			continue
		}
		var out []string
		for _, e := range ix.In[i] {
			s := ix.ID(e.To)
			if !e.Sure {
				s += "?"
			}
			out = append(out, s)
		}
		for _, f := range ix.FileIn[i] {
			out = append(out, ix.Files[f].Path)
		}
		sort.Strings(out)
		return strings.Join(out, " ")
	}
	t.Fatalf("no symbol %s", target)
	return ""
}

func TestResolve(t *testing.T) {
	cases := []struct {
		name   string
		files  map[string]string
		target string
		want   string
	}{
		{"go: package and method", map[string]string{
			"go.mod":    "module example.com/shop\n",
			"db/db.go":  "package db\ntype Repo struct{}\nfunc (r *Repo) Save() {}\nfunc Open() *Repo { return nil }\n",
			"api/a.go":  "package api\nimport \"example.com/shop/db\"\nfunc Use(r *db.Repo) { r.Save() }\nfunc Start() { x := db.Open(); x.Save() }\n",
			"web/w.go":  "package web\ntype File struct{}\nfunc (f *File) Save() {}\nfunc Use(f *File) { f.Save() }\n",
			"api/b.go":  "package api\nfunc Save() {}\nfunc other() { Save() }\n",
			"x/y/db.go": "package db\nfunc Open() {}\n",
		}, "db/db.go#Repo.Save", "api/a.go#Start? api/a.go#Use"},
		{"ts: barrel, alias and namespace", map[string]string{
			"src/lib/pay.ts":   "export function pay() {}\n",
			"src/lib/index.ts": "export { pay } from './pay'\n",
			"src/a.ts":         "import { pay } from './lib'\nexport function a() { pay() }\n",
			"src/b.ts":         "import * as lib from '@/lib'\nexport function b() { lib.pay() }\n",
			"src/c.ts":         "function pay() {}\nexport function c() { pay() }\n",
			"src/d.ts":         "import { pay } from 'stripe'\nexport function d() { pay() }\n",
		}, "src/lib/pay.ts#pay", "src/a.ts#a src/b.ts#b"},
		{"python: the package wins over a test fixture with its name", map[string]string{
			"src/shop/__init__.py":    "from .pay import charge\n",
			"src/shop/pay.py":         "def charge(): pass\n",
			"tests/fixtures/shop.py":  "def charge(): pass\n",
			"src/web/views.py":        "import shop\ndef view():\n    shop.charge()\n",
			"src/web/relative.py":     "from shop.pay import charge\ndef go():\n    charge()\n",
			"examples/unrelated.py":   "def charge(): pass\ndef f():\n    charge()\n",
			"src/shop/neighbour.py":   "from . import pay\ndef n():\n    pay.charge()\n",
			"src/other/pay.py":        "x = 1\n",
			"src/other/pay_client.py": "import requests\ndef n():\n    requests.charge()\n",
		}, "src/shop/pay.py#charge", "src/shop/neighbour.py#n src/web/relative.py#go src/web/views.py#view"},
		{"java: fields, same package and imports", map[string]string{
			"a/com/shop/Repo.java":     "package com.shop;\npublic class Repo { public void save() {} }\n",
			"a/com/shop/Cart.java":     "package com.shop;\nclass Cart { Repo repo; void add() { repo.save(); } }\n",
			"a/com/web/Page.java":      "package com.web;\nimport com.shop.Repo;\nclass Page { void show(Repo r) { r.save(); } }\n",
			"a/com/web/Unrelated.java": "package com.web;\nclass Unrelated { void save() {} void go() { save(); } }\n",
		}, "a/com/shop/Repo.java#Repo.save", "a/com/shop/Cart.java#Cart.add a/com/web/Page.java#Page.show"},
		{"rust: crate paths", map[string]string{
			"src/db.rs":   "pub struct Repo {}\nimpl Repo { pub fn save(&self) {} }\npub fn open() {}\n",
			"src/main.rs": "mod db;\nuse crate::db::open;\nfn main() { open(); }\nfn s(r: &db::Repo) { r.save() }\n",
		}, "src/db.rs#open", "src/main.rs#main"},
	}
	for _, c := range cases {
		if got := uses(t, c.files, c.target); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}
