package app

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/template/parse"

	"openholm.com/core/module"
	"openholm.com/core/theme"
)

// The field check of theme check: the block and page templates of a theme are walked with what their dot
// means (a block's view, block data at a schema node, an entry's fields), and each field read is checked against
// the schema and recorded. Anything the walk cannot follow means "other" and is never an error.

// fieldRead is a top-level field read by a template: owner is "block:<type>" or "type:<content type>".
type fieldRead struct{ owner, field string }

// fieldError is a read of a field the schema does not have.
type fieldError struct {
	file string
	line int
	msg  string
}

func (e fieldError) String() string { return fmt.Sprintf("%s:%d: %s", e.file, e.line, e.msg) }

// fieldAnalysis is what the walk found in one theme.
type fieldAnalysis struct {
	reads  map[fieldRead]bool
	errors []fieldError
}

type meaningKind int

const (
	mOther    meaningKind = iota
	mView                 // a block's View (owner block:<type>)
	mData                 // block data or entry fields at node, below path
	mPage                 // a page template's dot (module.View) of content type owner
	mPageData             // .Data of a page template: a module's entry view
	mDict                 // a dict literal
)

// meaning is what an expression stands for during the walk.
type meaning struct {
	kind     meaningKind
	owner    string // "block:<type>" or "type:<content type>"
	label    string // "block <type>" or "type <content type>", for messages
	node     *schemaNode
	path     []string // field names from the data root to node
	prepared bool     // the template gets data a prepare step reshaped: reads are recorded, never errors
	dict     map[string]meaning
}

var other = meaning{}

// key identifies a meaning for the walk memo.
func (m meaning) key() string {
	switch m.kind {
	case mOther:
		return "o"
	case mDict:
		var b strings.Builder
		b.WriteString("d{")
		for _, k := range slices.Sorted(maps.Keys(m.dict)) {
			b.WriteString(k + ":" + m.dict[k].key() + ",")
		}
		return b.String() + "}"
	}
	return fmt.Sprintf("%d|%s|%s|%v", m.kind, m.owner, strings.Join(m.path, "."), m.prepared)
}

// fieldWalker walks the templates of one theme.
type fieldWalker struct {
	trees  map[string]*parse.Tree
	blocks map[string]module.BlockSchema
	types  map[string]json.RawMessage
	nodes  map[string]*schemaNode // owner → its schema root
	seen   map[string]bool        // template name + meaning key: walked already
	out    fieldAnalysis
}

// analyzeFields walks every block/<type> template of th (its own and the module defaults it does not override)
// whose type is in blocks, and every page/<content type>[/<slug>] template whose type is in types.
func analyzeFields(th *theme.Theme, blocks map[string]module.BlockSchema, types map[string]json.RawMessage) fieldAnalysis {
	w := &fieldWalker{trees: map[string]*parse.Tree{}, blocks: blocks, types: types, nodes: map[string]*schemaNode{},
		seen: map[string]bool{}, out: fieldAnalysis{reads: map[fieldRead]bool{}}}
	all := append(th.Trees(), th.DefaultTrees()...)
	for _, tree := range all {
		w.trees[tree.Name] = tree
	}
	for _, tree := range all {
		if typ, ok := strings.CutPrefix(tree.Name, "block/"); ok {
			if _, known := blocks[typ]; known {
				w.template(tree.Name, w.blockView(typ), 0)
			}
		}
		if rest, ok := strings.CutPrefix(tree.Name, "page/"); ok {
			typ, _, _ := strings.Cut(rest, "/")
			if _, known := types[typ]; known {
				w.template(tree.Name, meaning{kind: mPage, owner: "type:" + typ, label: "type " + typ}, 0)
			}
		}
	}
	return w.out
}

func (w *fieldWalker) blockView(typ string) meaning {
	return meaning{kind: mView, owner: "block:" + typ, label: "block " + typ, prepared: w.blocks[typ].Prepared}
}

// root is the schema root of owner.
func (w *fieldWalker) root(owner string) *schemaNode {
	if n, ok := w.nodes[owner]; ok {
		return n
	}
	var raw json.RawMessage
	if typ, ok := strings.CutPrefix(owner, "block:"); ok {
		raw = w.blocks[typ].Schema
	} else {
		raw = w.types[strings.TrimPrefix(owner, "type:")]
	}
	n := parseSchemaNode(raw)
	w.nodes[owner] = n
	return n
}

// maxCallDepth bounds nested template calls: a recursive part whose meaning changes each level (a dict wrapping its
// dot) would never hit the memo.
const maxCallDepth = 32

// template walks the named template with dot once per meaning. After a render html/template's escaper calls a part
// under a derived name ("p$htmltemplate_stateJS…") that the set does not list: the part itself is walked.
func (w *fieldWalker) template(name string, dot meaning, depth int) {
	if depth > maxCallDepth {
		return
	}
	tree := w.trees[name]
	if tree == nil {
		if base, _, ok := strings.Cut(name, "$htmltemplate_"); ok {
			name, tree = base, w.trees[base]
		}
	}
	if tree == nil {
		return
	}
	k := name + "\x00" + dot.key()
	if w.seen[k] {
		return
	}
	w.seen[k] = true
	s := &walkState{w: w, tree: tree, depth: depth, scope: &scope{vars: map[string]meaning{"$": dot}}}
	s.list(tree.Root, dot)
}

// scope holds the variables of one control structure; parent is the enclosing one.
type scope struct {
	vars   map[string]meaning
	parent *scope
}

// walkState is the walk of one template tree with its variables.
type walkState struct {
	w     *fieldWalker
	tree  *parse.Tree
	depth int // nested template calls
	scope *scope
}

// scoped is the state for a nested control structure (if, with, range and their else).
func (s *walkState) scoped() *walkState {
	return &walkState{w: s.w, tree: s.tree, depth: s.depth, scope: &scope{vars: map[string]meaning{}, parent: s.scope}}
}

// lookup is the meaning of variable name, from the innermost scope out.
func (s *walkState) lookup(name string) (meaning, bool) {
	for sc := s.scope; sc != nil; sc = sc.parent {
		if m, ok := sc.vars[name]; ok {
			return m, true
		}
	}
	return other, false
}

// assign gives variable name a new meaning ($x = …). In the scope that declared it the value is certain; from a nested
// scope the outer scopes may keep either value afterwards, so they keep the meaning only when both agree.
func (s *walkState) assign(name string, m meaning) {
	s.scope.vars[name] = m
	for sc := s.scope.parent; sc != nil; sc = sc.parent {
		if old, ok := sc.vars[name]; ok {
			sc.vars[name] = join(old, m)
		}
	}
}

// join is a meaning both a and b allow: a when they are the same, else other.
func join(a, b meaning) meaning {
	if a.key() == b.key() {
		return a
	}
	return other
}

// loosen makes every variable assigned anywhere in l mean other in the scopes outside: a range body runs again with
// the value an earlier pass assigned.
func (s *walkState) loosen(l *parse.ListNode) {
	for _, name := range assignedIn(l) {
		for sc := s.scope; sc != nil; sc = sc.parent {
			if _, ok := sc.vars[name]; ok {
				sc.vars[name] = other
			}
		}
	}
}

// assignedIn lists the variables a list assigns ($x = …), nested structures included.
func assignedIn(n parse.Node) []string {
	var out []string
	var visit func(parse.Node)
	pipe := func(p *parse.PipeNode) {
		if p != nil && p.IsAssign {
			for _, v := range p.Decl {
				out = append(out, v.Ident[0])
			}
		}
	}
	visit = func(n parse.Node) {
		switch n := n.(type) {
		case *parse.ListNode:
			if n != nil {
				for _, x := range n.Nodes {
					visit(x)
				}
			}
		case *parse.ActionNode:
			pipe(n.Pipe)
		case *parse.IfNode:
			pipe(n.Pipe)
			visit(n.List)
			visit(n.ElseList)
		case *parse.WithNode:
			pipe(n.Pipe)
			visit(n.List)
			visit(n.ElseList)
		case *parse.RangeNode:
			pipe(n.Pipe)
			visit(n.List)
			visit(n.ElseList)
		}
	}
	visit(n)
	return out
}

func (s *walkState) list(l *parse.ListNode, dot meaning) {
	if l == nil {
		return
	}
	for _, n := range l.Nodes {
		s.node(n, dot)
	}
}

func (s *walkState) node(n parse.Node, dot meaning) {
	switch n := n.(type) {
	case *parse.ActionNode:
		s.declare(n.Pipe, s.pipe(n.Pipe, dot), false)
	case *parse.IfNode:
		inner := s.scoped()
		inner.declare(n.Pipe, inner.pipe(n.Pipe, dot), false)
		inner.list(n.List, dot)
		s.scoped().list(n.ElseList, dot)
	case *parse.WithNode:
		inner := s.scoped()
		m := inner.pipe(n.Pipe, dot)
		inner.declare(n.Pipe, m, false)
		inner.list(n.List, m)
		s.scoped().list(n.ElseList, dot)
	case *parse.RangeNode:
		s.loosen(n.List)
		inner := s.scoped()
		elem := element(inner.pipe(n.Pipe, dot))
		inner.declare(n.Pipe, elem, true)
		inner.list(n.List, elem)
		s.scoped().list(n.ElseList, dot)
	case *parse.TemplateNode:
		arg := other
		if n.Pipe != nil {
			arg = s.pipe(n.Pipe, dot)
		}
		s.w.template(n.Name, arg, s.depth+1)
	case *parse.ListNode:
		s.list(n, dot)
	}
}

// declare binds the variables a pipeline declares or assigns: one variable takes m; in a range, two take the index
// (other) and the element m.
func (s *walkState) declare(p *parse.PipeNode, m meaning, isRange bool) {
	if p == nil {
		return
	}
	for i, v := range p.Decl {
		switch {
		case isRange && len(p.Decl) == 2 && i == 0:
			s.scope.vars[v.Ident[0]] = other
		case p.IsAssign:
			s.assign(v.Ident[0], m)
		default:
			s.scope.vars[v.Ident[0]] = m
		}
	}
}

// element is what ranging over m gives each step.
func element(m meaning) meaning {
	if m.kind != mData {
		return other
	}
	if m.prepared || m.node.open {
		return meaning{kind: mData, owner: m.owner, label: m.label, node: openNode, path: m.path, prepared: m.prepared}
	}
	if m.node.items == nil {
		return other
	}
	return meaning{kind: mData, owner: m.owner, label: m.label, node: m.node.items, path: m.path, prepared: m.prepared}
}

// pipe evaluates a pipeline: the meaning of its last command. A command's input from the one before is a func
// argument, which reads nothing.
func (s *walkState) pipe(p *parse.PipeNode, dot meaning) meaning {
	if p == nil {
		return other
	}
	result := other
	for _, cmd := range p.Cmds {
		if id, ok := cmd.Args[0].(*parse.IdentifierNode); ok && strings.HasPrefix(id.Ident, "_html_template_") {
			continue // added by html/template's escaper: the value passes through
		}
		result = s.command(cmd, dot)
	}
	return result
}

func (s *walkState) command(cmd *parse.CommandNode, dot meaning) meaning {
	first := cmd.Args[0]
	if id, ok := first.(*parse.IdentifierNode); ok {
		return s.call(id.Ident, cmd.Args[1:], cmd, dot)
	}
	m := s.arg(first, dot)
	for _, a := range cmd.Args[1:] { // a method call: its arguments are read like any func's
		s.arg(a, dot)
	}
	if len(cmd.Args) > 1 {
		return other
	}
	return m
}

// call evaluates a func call: index, dict, include and the builtins have a meaning; any other func reads only the
// leaf fields given to it.
func (s *walkState) call(name string, args []parse.Node, cmd *parse.CommandNode, dot meaning) meaning {
	switch name {
	case "index":
		if len(args) == 0 {
			return other
		}
		m := s.arg(args[0], dot)
		for _, a := range args[1:] {
			switch a := a.(type) {
			case *parse.StringNode:
				m = s.field(m, a.Text, a)
			case *parse.NumberNode:
				m = element(m)
			default:
				s.arg(a, dot)
				m = other
			}
		}
		return m
	case "dict":
		d := meaning{kind: mDict, dict: map[string]meaning{}}
		for i := 0; i < len(args); i++ {
			v := other
			if i+1 < len(args) {
				v = s.arg(args[i+1], dot)
			}
			if k, ok := args[i].(*parse.StringNode); ok {
				d.dict[k.Text] = v
			} else {
				s.arg(args[i], dot)
			}
			i++
		}
		return d
	case "include":
		if len(args) >= 1 {
			if n, ok := args[0].(*parse.StringNode); ok {
				arg := other
				if len(args) > 1 {
					arg = s.arg(args[1], dot)
				}
				s.w.template(n.Text, arg, s.depth+1)
				return other
			}
		}
	}
	for _, a := range args {
		s.arg(a, dot)
	}
	return other
}

// arg evaluates one operand.
func (s *walkState) arg(n parse.Node, dot meaning) meaning {
	switch n := n.(type) {
	case *parse.DotNode:
		return dot
	case *parse.FieldNode:
		return s.chain(dot, n.Ident, n)
	case *parse.VariableNode:
		m, ok := s.lookup(n.Ident[0])
		if !ok {
			return other
		}
		return s.chain(m, n.Ident[1:], n)
	case *parse.ChainNode:
		return s.chain(s.arg(n.Node, dot), n.Field, n)
	case *parse.PipeNode:
		inner := s.scoped()
		m := inner.pipe(n, dot)
		inner.declare(n, m, false)
		return m
	}
	return other
}

func (s *walkState) chain(m meaning, idents []string, at parse.Node) meaning {
	for _, id := range idents {
		m = s.field(m, id, at)
	}
	return m
}

// field is m.name: a read (and maybe an error) on data, a step on views and dicts.
func (s *walkState) field(m meaning, name string, at parse.Node) meaning {
	switch m.kind {
	case mView:
		if name == "Data" {
			return meaning{kind: mData, owner: m.owner, label: m.label, node: s.w.root(m.owner), prepared: m.prepared}
		}
	case mPage:
		if name == "Data" {
			return meaning{kind: mPageData, owner: m.owner, label: m.label}
		}
	case mPageData:
		if name == "Fields" {
			return meaning{kind: mData, owner: m.owner, label: m.label, node: s.w.root(m.owner)}
		}
	case mDict:
		return m.dict[name]
	case mData:
		top := name
		if len(m.path) > 0 {
			top = m.path[0]
		}
		path := append(slices.Clip(m.path), name)
		if m.prepared {
			s.w.out.reads[fieldRead{m.owner, top}] = true
			return meaning{kind: mData, owner: m.owner, label: m.label, node: openNode, path: path, prepared: true}
		}
		child, known := m.node.field(name)
		if !known {
			s.unknown(m, name, at)
			return other
		}
		s.w.out.reads[fieldRead{m.owner, top}] = true
		return meaning{kind: mData, owner: m.owner, label: m.label, node: child, path: path}
	}
	return other
}

// unknown records the read of field name the node m does not have.
func (s *walkState) unknown(m meaning, name string, at parse.Node) {
	prefix := strings.Join(m.path, ".")
	full := name
	if prefix != "" {
		full = prefix + "." + name
	}
	msg := fmt.Sprintf("%s: field %q is not in the schema", m.label, full)
	if guess := nearest(name, slices.Collect(maps.Keys(m.node.props))); guess != "" {
		if prefix != "" {
			guess = prefix + "." + guess
		}
		msg += fmt.Sprintf(" (did you mean %q?)", guess)
	}
	s.w.out.errors = append(s.w.out.errors, fieldError{file: s.tree.ParseName, line: nodeLine(s.tree, at), msg: msg})
}

// nearest is the one name within edit distance 2 of s; "" when none or more than one.
func nearest(s string, names []string) string {
	found := ""
	for _, n := range names {
		if editDistance(s, n) <= 2 {
			if found != "" {
				return ""
			}
			found = n
		}
	}
	return found
}

// editDistance is the Damerau–Levenshtein distance (adjacent swaps count one) of a and b.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	d := make([][]int, len(ra)+1)
	for i := range d {
		d[i] = make([]int, len(rb)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(ra)][len(rb)]
}
