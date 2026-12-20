package lang

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	gotoken "go/token"
	"path"
	"sort"
	"strconv"
	"strings"
)

var goKeywords = keywordSet(`append cap close complex copy delete len make new panic print println real recover
	string int int8 int16 int32 int64 uint uint8 uint16 uint32 uint64 float32 float64 bool byte rune error any
	nil true false iota break case chan const continue default defer else fallthrough for func go goto if import
	interface map package range return select struct switch type var`)

func keywordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

func parseGo(s *source) {
	f, src := s.file, s.text
	toks, comments := scanGo(src)
	s.toks, s.comments = toks, comments
	fset := gotoken.NewFileSet()
	tree, _ := parser.ParseFile(fset, f.Path, src, parser.ParseComments|parser.SkipObjectResolution)
	if tree == nil {
		return
	}
	if tree.Name != nil {
		f.Package = tree.Name.Name
	}
	for _, im := range tree.Imports {
		p, err := strconv.Unquote(im.Path.Value)
		if err != nil {
			continue
		}
		alias := path.Base(p)
		if im.Name != nil {
			alias = im.Name.Name
		}
		f.Imports = append(f.Imports, Import{Path: p, Alias: alias})
	}
	off := func(p gotoken.Pos) int { return min(fset.Position(p).Offset, len(src)) }
	// Half-typed code can have an end before its start.
	part := func(a, b gotoken.Pos) (from, to int) { return off(a), max(off(a), off(b)) }
	line := func(p gotoken.Pos) int { return fset.Position(p).Line }
	span := func(a, b int) (lo, hi int) {
		lo = sort.Search(len(toks), func(i int) bool { return toks[i].off >= a })
		hi = sort.Search(len(toks), func(i int) bool { return toks[i].off >= b })
		return lo, max(lo, hi)
	}
	var spans [][2]int
	defer func() { s.spans = spans }()
	add := func(s Symbol, from, sigEnd, to int, wholeSig bool, types map[string]string) {
		to = max(from, to)
		sigEnd = min(max(from, sigEnd), to)
		lo, hi := span(from, to)
		body := toks[lo:hi]
		_, sigHi := span(from, sigEnd)
		s.BodyHash = hashTokens(body)
		s.SigHash = hashTokens(toks[lo:sigHi])
		if wholeSig {
			s.SigHash = s.BodyHash
		}
		s.Sig = oneLine(src[from:sigEnd], 200)
		s.Refs = typeRefs(collectRefs(body, s.Name, goKeywords), types)
		s.Shape = shape(body, s.Name)
		f.Symbols = append(f.Symbols, s)
		spans = append(spans, [2]int{lo, hi})
	}
	for _, d := range tree.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			s := Symbol{Name: d.Name.Name, Kind: "func", Line: line(d.Pos()), End: line(d.End()), Doc: oneLine(d.Doc.Text(), 240)}
			if d.Recv != nil && len(d.Recv.List) > 0 {
				s.Kind, s.Owner = "method", recvName(d.Recv.List[0].Type)
			}
			sigEnd := off(d.Type.End())
			add(s, off(d.Pos()), sigEnd, off(d.End()), false, goTypes(d))
		case *ast.GenDecl:
			group := ""
			for _, spec := range d.Specs {
				doc := d.Doc.Text()
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					if spec.Doc != nil {
						doc = spec.Doc.Text()
					}
					from, to := part(spec.Pos(), spec.End())
					sigEnd := to
					if i := strings.IndexByte(src[from:to], '{'); i >= 0 {
						sigEnd = from + i
					}
					add(Symbol{Name: spec.Name.Name, Kind: "type", Line: line(spec.Pos()), End: line(spec.End()), Doc: oneLine(doc, 240), Members: goMembers(spec.Type)}, from, sigEnd, to, true, nil)
				case *ast.ValueSpec:
					if spec.Doc != nil {
						doc = spec.Doc.Text()
					}
					// In a const block, values of one type, or one iota list, belong together.
					if d.Tok == gotoken.CONST {
						if t := typeName(spec.Type); t != "" {
							group = t
						} else if len(spec.Values) > 0 {
							group = ""
							from, to := part(spec.Pos(), spec.End())
							if d.Lparen.IsValid() && strings.Contains(src[from:to], "iota") {
								group = spec.Names[0].Name
							}
						}
					}
					for _, n := range spec.Names {
						if n.Name == "_" {
							continue
						}
						from, to := part(spec.Pos(), spec.End())
						sigEnd := to
						if i := strings.IndexByte(src[from:to], '{'); i >= 0 {
							sigEnd = from + i
						}
						add(Symbol{Name: n.Name, Kind: "var", Group: group, Line: line(spec.Pos()), End: line(spec.End()), Doc: oneLine(doc, 240)}, from, sigEnd, to, false, nil)
					}
				}
			}
		}
	}
}

// goMembers lists a struct's fields or an interface's methods.
func goMembers(e ast.Expr) []string {
	var l *ast.FieldList
	switch e := e.(type) {
	case *ast.StructType:
		l = e.Fields
	case *ast.InterfaceType:
		l = e.Methods
	}
	if l == nil {
		return nil
	}
	var out []string
	for _, f := range l.List {
		for _, n := range f.Names {
			out = append(out, n.Name)
		}
	}
	return out
}

// goTypes maps a function's receiver, parameters and obvious locals to the
// names of their types.
func goTypes(d *ast.FuncDecl) map[string]string {
	types := typeMap{}
	fields := func(l *ast.FieldList) {
		if l == nil {
			return
		}
		for _, f := range l.List {
			for _, n := range f.Names {
				types.add(n.Name, typeName(f.Type))
			}
		}
	}
	fields(d.Recv)
	fields(d.Type.Params)
	fields(d.Type.Results)
	if d.Body == nil {
		return types
	}
	ast.Inspect(d.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			fields(n.Type.Params)
		case *ast.ValueSpec:
			for _, id := range n.Names {
				types.add(id.Name, typeName(n.Type))
			}
		case *ast.AssignStmt:
			if n.Tok != gotoken.DEFINE || len(n.Lhs) != len(n.Rhs) {
				return true
			}
			for i, l := range n.Lhs {
				id, ok := l.(*ast.Ident)
				if !ok {
					continue
				}
				r := n.Rhs[i]
				if u, ok := r.(*ast.UnaryExpr); ok {
					r = u.X
				}
				name := ""
				if c, ok := r.(*ast.CompositeLit); ok {
					name = typeName(c.Type)
				}
				types.add(id.Name, name)
			}
		}
		return true
	})
	return types
}

func typeName(e ast.Expr) string {
	if p, ok := e.(*ast.StarExpr); ok {
		e = p.X
	}
	if s, ok := e.(*ast.SelectorExpr); ok {
		return s.Sel.Name
	}
	return recvName(e)
}

func recvName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return recvName(e.X)
	case *ast.IndexExpr:
		return recvName(e.X)
	case *ast.IndexListExpr:
		return recvName(e.X)
	case *ast.ParenExpr:
		return recvName(e.X)
	case *ast.Ident:
		return e.Name
	}
	return ""
}

func scanGo(src string) ([]token, []comment) {
	fset := gotoken.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, []byte(src), func(gotoken.Position, string) {}, scanner.ScanComments)
	var toks []token
	var comments []comment
	for {
		pos, tok, lit := s.Scan()
		if tok == gotoken.EOF {
			return toks, comments
		}
		off, ln := file.Offset(pos), file.Line(pos)
		switch {
		case tok == gotoken.COMMENT:
			comments = append(comments, comment{ln, ln + strings.Count(lit, "\n"), lit})
			continue
		case tok == gotoken.SEMICOLON && lit != ";":
			continue // inserted by the scanner, so it is only formatting
		}
		t := token{kind: tPunct, text: tok.String(), line: ln, off: off}
		if lit != "" {
			t.text = lit
		}
		switch tok {
		case gotoken.IDENT:
			t.kind = tIdent
		case gotoken.STRING, gotoken.CHAR:
			t.kind = tString
		case gotoken.INT, gotoken.FLOAT, gotoken.IMAG:
			t.kind = tNumber
		}
		if tok == gotoken.ILLEGAL {
			continue
		}
		t.end = off + len(t.text)
		t.endLine = ln + strings.Count(t.text, "\n")
		// A trailing comma appears only when a list is split over lines.
		if n := len(toks); t.kind == tPunct && n > 0 && toks[n-1].text == "," &&
			(t.text == ")" || t.text == "}" || t.text == "]") {
			toks = toks[:n-1]
		}
		toks = append(toks, t)
	}
}
