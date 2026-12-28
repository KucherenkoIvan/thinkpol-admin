package devmap

import (
	"fmt"
	"slices"
	"strings"

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// specText changes a spec's text in places and leaves the rest as it is. A place
// is a path of field names and list indexes. Every change looks for it in the
// text as the one before left it; after an error nothing more happens.
type specText struct {
	text string
	err  error
}

func (t *specText) fail(line int) {
	if t.err == nil {
		t.err = fmt.Errorf("line %d is written in a way that can't be changed here", line)
	}
}

// inside are the fields of a mapping or the items of a list.
func inside(n ast.Node) []ast.Node {
	switch n := n.(type) {
	case *ast.MappingNode:
		out := make([]ast.Node, len(n.Values))
		for i, f := range n.Values {
			out[i] = f
		}
		return out
	case *ast.MappingValueNode:
		return []ast.Node{n}
	case *ast.SequenceNode:
		return n.Values
	}
	return nil
}

func isFlow(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.MappingNode:
		return n.IsFlowStyle
	case *ast.SequenceNode:
		return n.IsFlowStyle
	}
	return false
}

func indexOf(n ast.Node, field string) int {
	return slices.IndexFunc(inside(n), func(o ast.Node) bool {
		f, ok := o.(*ast.MappingValueNode)
		return ok && f.Key.GetToken().Value == field
	})
}

// find returns nils for a place that isn't there. A field's own node, among its
// siblings, is the one with the key; node is its value.
func (t *specText) find(place ...any) (parent, node ast.Node, i int) {
	if t.err != nil {
		return nil, nil, 0
	}
	file, err := parser.ParseBytes([]byte(t.text), 0)
	if err != nil {
		t.err = err
		return nil, nil, 0
	}
	node = file.Docs[0].Body
	for _, step := range place {
		parent = node
		switch step := step.(type) {
		case int:
			i = step
		case string:
			i = indexOf(parent, step)
		}
		if i < 0 || i >= len(inside(parent)) {
			return nil, nil, 0
		}
		node = inside(parent)[i]
		if f, ok := node.(*ast.MappingValueNode); ok && isField(step) {
			node = f.Value
		}
	}
	return parent, node, i
}

func isField(step any) bool { _, ok := step.(string); return ok }

// offset is where a line begins, or the text ends.
func (t *specText) offset(line int) int {
	at := 0
	for range line - 1 {
		i := strings.IndexByte(t.text[at:], '\n')
		if i < 0 {
			return len(t.text)
		}
		at += i + 1
	}
	return at
}

func (t *specText) lineOf(at int) int { return strings.Count(t.text[:at], "\n") + 1 }

// at is the offset of a line and a column, which counts characters.
func (t *specText) at(line, column int) int {
	at := t.offset(line)
	for i := range t.text[at:] {
		if column--; column == 0 {
			return at + i
		}
	}
	return len(t.text)
}

func (t *specText) start(n ast.Node) int {
	switch v := n.(type) {
	case *ast.MappingValueNode:
		return t.start(v.Key)
	case *ast.MappingNode:
		if !v.IsFlowStyle {
			return t.start(v.Values[0])
		}
		return t.at(v.Start.Position.Line, v.Start.Position.Column)
	}
	p := n.GetToken().Position
	return t.at(p.Line, p.Column)
}

// end is right behind the last character of a node.
func (t *specText) end(n ast.Node) int {
	switch v := n.(type) {
	case *ast.MappingValueNode:
		if _, none := v.Value.(*ast.NullNode); none {
			return t.end(v.Key) + 1
		}
		return t.end(v.Value)
	case *ast.MappingNode:
		if v.IsFlowStyle {
			return t.at(v.End.Position.Line, v.End.Position.Column) + 1
		}
		return t.end(v.Values[len(v.Values)-1])
	case *ast.SequenceNode:
		if v.IsFlowStyle {
			return t.at(v.End.Position.Line, v.End.Position.Column) + 1
		}
		return t.end(v.Values[len(v.Values)-1])
	}
	at, plain := t.start(n), n.GetToken().Value
	rest := t.text[at:]
	if rest != "" && (rest[0] == '"' || rest[0] == '\'') {
		if text, _, closed := strings.Cut(rest[1:], rest[:1]); closed && !strings.Contains(text, `\`) {
			return at + len(text) + 2
		}
	} else if strings.HasPrefix(rest, plain) {
		return at + len(plain)
	}
	t.fail(t.lineOf(at))
	return at
}

func (t *specText) splice(from, to int, with string) {
	if t.err == nil {
		t.text = t.text[:from] + with + t.text[to:]
	}
}

// inFlow quotes a value that a flow list or mapping would misread, unless it is one.
func inFlow(text string) string {
	if !strings.HasPrefix(text, "[") && !strings.HasPrefix(text, "{") && strings.ContainsAny(text, "[]{},") {
		return `"` + text + `"`
	}
	return text
}

// set replaces a single value.
func (t *specText) set(text string, place ...any) {
	if parent, n, _ := t.find(place...); n != nil {
		if isFlow(parent) {
			text = inFlow(text)
		}
		t.replace(n, text)
	}
}

// replace keeps a value's quotes.
func (t *specText) replace(n ast.Node, text string) {
	from, to := t.start(n), t.end(n)
	if quote := t.text[from:to][:1]; quote == `"` || quote == "'" {
		text = quote + strings.Trim(text, `"`) + quote
	}
	t.splice(from, to, text)
}

// remove takes out a field or an item, with its lines unless it shares them.
func (t *specText) remove(place ...any) {
	parent, _, i := t.find(place...)
	if parent == nil {
		return
	}
	siblings := inside(parent)
	from, to := t.start(siblings[i]), t.end(siblings[i])
	if isFlow(parent) {
		if i+1 < len(siblings) {
			to = t.start(siblings[i+1])
		} else if i > 0 {
			from = t.end(siblings[i-1])
		}
		t.splice(from, to, "")
		return
	}
	first, next := t.offset(t.lineOf(from)), t.offset(t.lineOf(to)+1)
	lead, tail := strings.TrimSpace(t.text[first:from]), strings.TrimSpace(t.text[to:next])
	if _, list := parent.(*ast.SequenceNode); list && lead != "-" || !list && lead != "" || tail != "" && tail[0] != '#' {
		t.fail(t.lineOf(from))
	}
	t.splice(first, next, "")
}

// drop takes a mapping's field out if it is there.
func (t *specText) drop(field string, place ...any) {
	if _, n, _ := t.find(place...); n != nil && indexOf(n, field) >= 0 {
		t.remove(append(slices.Clone(place), field)...)
	}
}

// put sets a mapping's field to a single value or to flow YAML, and adds it
// behind the others if it is missing.
func (t *specText) put(field, text string, place ...any) {
	_, n, _ := t.find(place...)
	if n == nil {
		return
	}
	all := inside(n)
	last := all[len(all)-1]
	if indexOf(n, field) >= 0 {
		t.set(text, append(slices.Clone(place), field)...)
	} else if isFlow(n) {
		t.splice(t.end(last), t.end(last), ", "+field+": "+text)
	} else {
		t.addLines(t.lineOf(t.end(last))+1, strings.Repeat(" ", all[0].(*ast.MappingValueNode).Key.GetToken().Position.Column-1)+field+": "+text)
	}
}

// putIn is put for a field inside of others, which are added too if they are missing.
func (t *specText) putIn(fields []string, text string, place ...any) {
	_, n, _ := t.find(place...)
	switch {
	case n == nil:
		return
	case len(inside(n)) == 0: // nothing that a field could go behind
		t.fail(n.GetToken().Position.Line)
		return
	case len(fields) > 1 && indexOf(n, fields[0]) >= 0:
		t.putIn(fields[1:], text, append(slices.Clone(place), fields[0])...)
		return
	}
	for _, field := range slices.Backward(fields[1:]) {
		text = "{" + field + ": " + text + "}"
	}
	if all := inside(n); len(place) == 0 && !isFlow(n) { // as the other parts of a file
		t.addLines(t.lineOf(t.end(all[len(all)-1]))+1, fields[0]+":", "  "+text[1:len(text)-1])
		return
	}
	t.put(fields[0], text, place...)
}

// removeOut takes a field out with those around it that have no other.
func (t *specText) removeOut(place ...any) {
	for len(place) > 1 {
		if parent, _, _ := t.find(place...); len(inside(parent)) != 1 {
			break
		}
		place = place[:len(place)-1]
	}
	t.remove(place...)
}

func (t *specText) addLines(line int, lines ...string) {
	at, text := t.offset(line), strings.Join(lines, "\n")+"\n"
	if at > 0 && t.text[at-1] != '\n' {
		text = "\n" + text
	}
	t.splice(at, at, text)
}

// insert puts an item, given by its lines, into a list so that it is the i-th. A
// list under a top-level key that isn't there is added.
func (t *specText) insert(i int, item []string, place ...any) {
	parent, n, at := t.find(place...)
	if parent == nil && t.err == nil && len(place) == 1 {
		t.addLines(t.lineOf(len(t.text)), "", place[0].(string)+":")
		parent, n, at = t.find(place...)
	}
	if n == nil {
		return
	}
	list, ok := n.(*ast.SequenceNode)
	if _, none := n.(*ast.NullNode); !ok && !none {
		t.fail(n.GetToken().Position.Line)
		return
	}
	if ok && list.IsFlowStyle {
		text := inFlow(item[0])
		if len(item) > 1 {
			text = "{" + strings.Join(item, ", ") + "}"
		}
		switch at := t.start(list) + 1; {
		case len(list.Values) == 0:
			t.splice(at, at, text)
		case i == 0:
			t.splice(at, at, text+", ")
		default:
			at = t.end(list.Values[i-1])
			t.splice(at, at, ", "+text)
		}
		return
	}
	line, indent := t.lineOf(t.start(inside(parent)[at]))+1, "  "
	if ok {
		indent = strings.Repeat(" ", list.Start.Position.Column-1)
		if i > 0 {
			line = t.lineOf(t.end(list.Values[i-1])) + 1
		}
		// an indented comment behind the last item is about the list
		for i == len(list.Values) && strings.HasPrefix(strings.TrimLeft(t.text[t.offset(line):], " "), "#") && t.text[t.offset(line)] == ' ' {
			line++
		}
	}
	lines := []string{indent + "- " + item[0]}
	for _, l := range item[1:] {
		lines = append(lines, indent+"  "+l)
	}
	t.addLines(line, lines...)
}

// behind is what follows an item on its line: a comment.
func (t *specText) behind(place ...any) string {
	parent, n, _ := t.find(place...)
	if n == nil || isFlow(parent) {
		return ""
	}
	rest, _, _ := strings.Cut(t.text[t.end(n):], "\n")
	return rest
}

// item are the lines of a list's item, to insert elsewhere.
func (t *specText) item(place ...any) []string {
	parent, n, _ := t.find(place...)
	if n == nil {
		return nil
	}
	from, to := t.start(n), t.end(n)
	lines := strings.Split(t.text[from:to], "\n")
	if isFlow(parent) || isFlow(n) {
		return []string{strings.Join(lines, " ")}
	}
	indent := from - t.offset(t.lineOf(from))
	for i, line := range lines[1:] {
		lines[i+1] = line[min(indent, len(line)-len(strings.TrimLeft(line, " "))):]
	}
	return lines
}

// replaceNames puts now in the place of every value was under a place.
func (t *specText) replaceNames(was, now string, place ...any) {
	_, n, _ := t.find(place...)
	var found []ast.Node
	var look func(n ast.Node)
	look = func(n ast.Node) {
		if s, ok := n.(*ast.StringNode); ok && s.Value == was {
			found = append(found, n)
		}
		for _, o := range inside(n) {
			if f, ok := o.(*ast.MappingValueNode); ok {
				o = f.Value
			}
			look(o)
		}
	}
	look(n)
	for _, n := range slices.Backward(found) {
		t.replace(n, now)
	}
}
