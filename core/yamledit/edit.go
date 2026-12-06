package yamledit

import "strings"

// Root returns the top-level mapping.
func (d *Document) Root() *Mapping { return d.root }

// Entry returns the entry with the given key, or nil if absent.
func (m *Mapping) Entry(key string) *Entry {
	for _, e := range m.entries {
		if e.key == key && !e.removed {
			return e
		}
	}
	return nil
}

// Keys returns the keys of the mapping's entries, in order.
func (m *Mapping) Keys() []string {
	keys := make([]string, 0, len(m.entries))
	for _, e := range m.entries {
		if !e.removed {
			keys = append(keys, e.key)
		}
	}
	return keys
}

// Indent returns the indentation column shared by the mapping's keys.
func (m *Mapping) Indent() int { return m.indent }

// NestedIndent returns how much deeper than the keys of the mapping the keys of
// a mapping in one of its values are indented, as written in the source, and
// whether one of its values is such a mapping.
func (m *Mapping) NestedIndent() (int, bool) {
	for _, e := range m.entries {
		if e.inserted || e.child == nil {
			continue
		}
		for _, c := range e.child.entries {
			if !c.inserted {
				return e.child.indent - m.indent, true
			}
		}
	}
	return 0, false
}

// EnsureMapping returns the nested block mapping that is this entry's
// value, creating an empty one (with keys at childIndent) when the value
// is currently empty. childIndent is ignored if a mapping already exists.
func (e *Entry) EnsureMapping(childIndent int) *Mapping {
	if e.child != nil {
		return e.child
	}
	e.child = &Mapping{doc: e.doc, indent: childIndent}
	e.childStart = e.bodyEnd
	e.childEnd = e.bodyEnd
	return e.child
}

// InsertEntry appends a new entry to the mapping. valueLines are the lines
// of the entry's value, each written with its indentation relative to the
// key (e.g. "  url: git@github.com:org/x.git"); InsertEntry prepends the
// mapping's own indentation so the result nests correctly. Keys are not
// deduplicated — the caller must ensure uniqueness.
//
// The key is written as given, so a key that isn't a plain scalar (`null`,
// `a: b`) has to be quoted by the caller. It's looked up by its value, without
// the quotes, as any other key.
func (m *Mapping) InsertEntry(key string, valueLines []string) {
	m.insertEntry(key, valueLines, false)
}

// InsertEntrySpaced is like InsertEntry but, when the mapping already has
// entries, separates the new entry from the preceding content with one blank
// line. This matches the per-project spacing `mani init` writes, so a project
// appended by `mani refresh` / `mani project add` doesn't look crammed against
// the entry above it. The first entry of an empty mapping gets no blank line.
func (m *Mapping) InsertEntrySpaced(key string, valueLines []string) {
	m.insertEntry(key, valueLines, true)
}

func (m *Mapping) insertEntry(key string, valueLines []string, spaced bool) {
	ind := strings.Repeat(" ", m.indent)
	eol := m.doc.eol

	var b strings.Builder
	if spaced && len(m.entries) > 0 {
		b.WriteString(eol) // blank line separating from the previous entry
	}
	b.WriteString(ind)
	b.WriteString(key)
	b.WriteString(":")
	b.WriteString(eol)
	for _, vl := range valueLines {
		b.WriteString(ind)
		b.WriteString(vl)
		b.WriteString(eol)
	}
	m.entries = append(m.entries, &Entry{key: parseKey(key + ":"), inserted: true, text: b.String()})
}

// InsertEntryValue appends a new entry to the mapping with its value on the
// line of its key (`key: value`). The value is written as given: it must be a
// value that fits on one line, such as a flow sequence (`[a, b]`).
func (m *Mapping) InsertEntryValue(key string, value string) {
	text := strings.Repeat(" ", m.indent) + key + ": " + value + m.doc.eol
	m.entries = append(m.entries, &Entry{key: parseKey(key + ":"), inserted: true, text: text})
}

// Text returns the key line and the value of an existing entry, as in the
// source, or as SetText set it: whole lines, the last one ending in a newline
// unless the source doesn't end in one. The comments and blank lines above the
// entry are not part of it.
func (e *Entry) Text() string {
	if e.inserted || e.replaced {
		return e.text
	}
	return string(e.doc.src[e.keyStart:e.bodyEnd])
}

// KeyLine returns the line number of the key of an existing entry in the
// source, counted from 1, as yaml.v3 counts them, or 0 for an inserted entry.
func (e *Entry) KeyLine() int {
	if e.inserted {
		return 0
	}
	for i, l := range e.doc.lines {
		if l.start == e.keyStart {
			return i + 1
		}
	}
	return 0
}

// SetText replaces the key line and the value of an existing entry with text,
// which is whole lines written at the indentation of the source. The comments
// and blank lines above the entry stay where they are, as does the entry among
// the others. What is in the value is replaced, its comments too: the caller
// keeps what it wants to keep, starting from Text.
func (e *Entry) SetText(text string) {
	if e.inserted {
		e.text = text
		return
	}
	e.replaced = true
	e.text = text
	e.child = nil
}

// RemoveEntry removes the entry with the given key. It reports whether an
// entry was actually removed.
//
// Comments above the entry are never removed, also not the one directly above
// it: a comment is something that was written by hand, and whether it's still
// of use without the entry isn't for an edit to decide. They stay where they
// are, with the blank lines around them. Blank lines that only set the entry
// apart from the one before it go with it.
//
// What is removed is the entry itself: its key and its value, which for a
// mapping includes the comments inside of it.
func (m *Mapping) RemoveEntry(key string) bool {
	for i, e := range m.entries {
		if e.key != key || e.removed {
			continue
		}

		keptEnd := e.headStart
		if !e.inserted && hasContent(m.doc.src[e.headStart:e.keyStart]) {
			keptEnd = e.keyStart
		}
		if keptEnd > e.headStart {
			e.removed = true
			e.keptEnd = keptEnd
		} else {
			m.entries = append(m.entries[:i], m.entries[i+1:]...)
		}
		return true
	}
	return false
}

// hasContent reports whether the trivia above an entry holds anything but
// blank lines: a comment.
func hasContent(head []byte) bool {
	return strings.TrimSpace(string(head)) != ""
}
