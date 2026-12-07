package yamledit

import (
	"bytes"
	"sort"
	"strings"
)

// Bytes renders the document. For an unmodified Document the result is
// byte-identical to the source passed to Parse.
func (d *Document) Bytes() []byte {
	var out []byte
	if d.bom {
		out = append(out, bom...)
	}
	if d.root == nil || len(d.root.entries) == 0 {
		return append(out, d.src...)
	}

	w := &writer{doc: d}
	w.b.Grow(len(d.src) + 256)
	w.source(0, d.headEnd)
	d.root.write(w)
	w.source(d.tailStart, len(d.src))
	return append(out, w.b.Bytes()...)
}

func (m *Mapping) write(w *writer) {
	written, afterRemoved := false, false
	for _, e := range m.entries {
		headLo := e.headStart
		if !e.removed && !e.inserted {
			switch {
			// The first one now, as the ones before it are removed: the
			// blank lines that set it apart from them go with them, unless
			// the first entry of the source was set apart from its key
			case !written && m.first != nil && e != m.first && !m.startsBlank():
				headLo = m.doc.skipBlankLines(headLo, e.keyStart)
			// After the comments that a removed entry leaves, which end in a
			// blank line already
			case afterRemoved && w.endsInBlankLine():
				headLo = m.doc.skipBlankLines(headLo, e.keyStart)
			}
		}
		e.write(w, headLo)
		written, afterRemoved = true, e.removed
	}
}

// startsBlank reports whether the first entry of the source starts with a
// blank line: the mapping is set apart from its key.
func (m *Mapping) startsBlank() bool {
	return m.doc.skipBlankLines(m.first.headStart, m.first.keyStart) > m.first.headStart
}

// skipBlankLines returns where the first line of src[lo:hi] that is not blank
// starts, or hi.
func (d *Document) skipBlankLines(lo, hi int) int {
	for _, l := range d.lines {
		if l.start < lo {
			continue
		}
		if l.start >= hi || !isBlank(l) {
			return min(l.start, hi)
		}
	}
	return hi
}

// write writes the entry, with its head trivia from headLo.
func (e *Entry) write(w *writer, headLo int) {
	if e.removed {
		w.source(e.headStart, e.keptEnd)
		return
	}
	if e.inserted {
		w.text(e.text)
		return
	}
	w.source(headLo, e.keyStart)
	if e.replaced {
		w.text(e.text)
		return
	}
	if e.child != nil {
		w.source(e.keyStart, e.childStart)
		e.child.write(w)
		w.source(e.childEnd, e.bodyEnd)
		return
	}
	w.source(e.keyStart, e.bodyEnd)
}

// writer renders a document from spans of its source and the text of inserted
// entries.
//
// It keeps one thing intact that the spans can't: a block scalar that keeps its
// trailing line breaks (|+) takes every blank line that follows it as part of
// its value. A blank line that was not after such a scalar in the source, and
// would be in what is written, is left out:
//
//	a:
//	  text: |+
//	    kept
//	b: 1
//	                 <- with b removed, this line would be part of text
//	c: 2
type writer struct {
	b   bytes.Buffer
	doc *Document

	// srcEnd is where the last span of the source that was written ends, or
	// -1 after the text of an inserted entry.
	srcEnd int

	// keepOpen is set while what is written ends in a block scalar that
	// keeps its trailing line breaks, and skipping while the blank lines that
	// would be added to it are left out.
	keepOpen bool
	skipping bool
}

// source writes src[lo:hi], which are whole lines.
func (w *writer) source(lo, hi int) {
	if lo >= hi {
		return
	}

	lines := w.doc.lines
	lineAt := func(offset int) int {
		return sort.Search(len(lines), func(i int) bool { return lines[i].end > offset })
	}

	// Something that was between the two in the source is not written
	if w.keepOpen && lo != w.srcEnd {
		w.skipping = true
	}
	w.srcEnd = hi

	if w.skipping {
		for i := lineAt(lo); i < len(lines) && lines[i].start < hi && isBlank(lines[i]); i++ {
			lo = lines[i].end
		}
		if lo >= hi {
			return
		}
		w.skipping = false
	}

	w.b.Write(w.doc.src[lo:hi])
	if i := lineAt(hi - 1); i < len(lines) {
		w.keepOpen = lines[i].keep
	}
}

// endsInBlankLine reports whether what is written ends in a blank line.
func (w *writer) endsInBlankLine() bool {
	b := w.b.Bytes()
	return bytes.HasSuffix(b, []byte("\n\n")) || bytes.HasSuffix(b, []byte("\n\r\n"))
}

// text writes the text of an inserted entry, which starts at its own
// indentation: what is written before it must end its line. When the source has
// no final newline (or a nested mapping is appended to a `key:`-only line that
// lacks one), it doesn't, and the new entry would be jammed onto it. This is
// the only place where a line is ended that the source did not end.
func (w *writer) text(text string) {
	ensureNewline(&w.b, w.doc.eol)

	// The blank line that sets the entry apart from the one before it
	if w.keepOpen {
		text = strings.TrimLeft(text, "\r\n")
	}

	w.b.WriteString(text)
	w.srcEnd = -1
	w.keepOpen = false
	w.skipping = false
}

func isBlank(l srcLine) bool {
	return strings.TrimLeft(l.text, " ") == ""
}

// ensureNewline appends eol unless the buffer is empty or already ends in a
// line terminator (a trailing "\n" covers both "\n" and "\r\n").
func ensureNewline(b *bytes.Buffer, eol string) {
	if bs := b.Bytes(); len(bs) > 0 && bs[len(bs)-1] != '\n' {
		b.WriteString(eol)
	}
}
