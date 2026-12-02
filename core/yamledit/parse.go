package yamledit

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Parse reads src into a Document. The top level is expected to be a block
// mapping (every mani.yaml is). Document markers (`---`, `...`) are rejected
// with a clear error: a mani config is one document, written without them.
//
// A Document that doesn't reproduce src byte for byte is rejected as well, so
// that a layout the parser doesn't understand results in an error and never in
// an edit that loses content.
//
// A byte order mark at the start of src, which some editors write, is kept: it
// is written in front of the document.
func Parse(src []byte) (*Document, error) {
	body, hasBOM := bytes.CutPrefix(src, bom)
	sc, err := scanLines(body)
	if err != nil {
		return nil, err
	}
	if err := rejectDocumentMarkers(sc); err != nil {
		return nil, err
	}

	doc := parseDocument(body, sc)
	doc.bom = hasBOM
	if !bytes.Equal(doc.Bytes(), src) {
		return nil, errors.New("yamledit: the layout of the document is not supported")
	}

	return doc, nil
}

// bom is the byte order mark of UTF-8.
var bom = []byte("\xef\xbb\xbf")

// rejectDocumentMarkers returns an error for a document marker (`---`, `...`).
// Content after a marker is a second document, and an edit of a document that
// has only a marker and comments would put the new content before it.
func rejectDocumentMarkers(sc *scanned) error {
	for i := range sc.lines {
		l := &sc.lines[i]
		if l.kind == kindOpaque || l.kind == kindTrivia || l.indent != 0 {
			continue
		}

		fields := strings.Fields(l.text)
		if len(fields) > 0 && (fields[0] == "---" || fields[0] == "...") {
			return fmt.Errorf("yamledit: the document marker `%s` is not supported (line %d)", fields[0], i+1)
		}
	}

	return nil
}

func parseDocument(src []byte, sc *scanned) *Document {
	doc := &Document{src: src, lines: sc.lines, eol: sc.eol}

	rootIndent := -1
	for _, l := range sc.lines {
		if l.kind == kindContent {
			rootIndent = l.indent
			break
		}
	}
	// A document of only blank and comment lines: what is added to it is
	// added after them
	if rootIndent < 0 {
		doc.root = &Mapping{doc: doc}
		doc.headEnd = len(src)
		doc.tailStart = len(src)
		return doc
	}

	root, next := parseMapping(doc, sc, 0, len(sc.lines), rootIndent)
	doc.root = root
	if next < len(sc.lines) {
		doc.tailStart = sc.lines[next].start
	} else {
		doc.tailStart = len(src)
	}
	return doc
}

// parseMapping parses the block-mapping entries at exactly `indent` within
// the line range [lo, hi). It returns the mapping and the index of the
// first line it did not consume — trailing trivia is left for the caller
// so it can be attached as the next sibling's head (or the document tail).
func parseMapping(doc *Document, sc *scanned, lo, hi, indent int) (*Mapping, int) {
	m := &Mapping{doc: doc, indent: indent}
	i := lo
	for i < hi {
		headLo := i
		for i < hi && sc.lines[i].kind == kindTrivia {
			i++
		}
		if i >= hi {
			return m, headLo
		}
		ln := sc.lines[i]
		if ln.kind != kindContent || ln.indent != indent || isSeqItem(ln.text) {
			// Dedent, unexpected indentation, or a sequence at this level:
			// not a mapping entry. Hand the gathered trivia back.
			return m, headLo
		}

		// The value runs until the next line that isn't indented deeper than
		// the key. The exception is a block sequence, which may sit at the
		// indentation of its key and is still the value of that key:
		//
		//   tags:
		//   - a
		//   - b
		keyIdx := i
		i++
		for i < hi {
			l := sc.lines[i]
			if l.kind == kindContent && (l.indent < indent || (l.indent == indent && !isSeqItem(l.text))) {
				break
			}
			i++
		}
		// Blank and comment lines after the value are the head of the next
		// entry, except for comments that are indented deeper than the key.
		// Those are part of this entry, such as a field that is commented out
		// at the end of it, and are kept or removed together with it.
		valEnd := i
		for valEnd > keyIdx+1 && sc.lines[valEnd-1].kind == kindTrivia {
			valEnd--
		}
		for j := i - 1; j >= valEnd; j-- {
			if l := sc.lines[j]; l.indent > indent && isComment(l) {
				valEnd = j + 1
				break
			}
		}

		m.entries = append(m.entries, buildEntry(doc, sc, headLo, keyIdx, valEnd, indent))
		i = valEnd
	}
	if len(m.entries) > 0 {
		m.first = m.entries[0]
	}
	return m, i
}

func buildEntry(doc *Document, sc *scanned, headLo, keyIdx, valEnd, indent int) *Entry {
	e := &Entry{
		key:       parseKey(sc.lines[keyIdx].text),
		doc:       doc,
		headStart: sc.lines[headLo].start,
		keyStart:  sc.lines[keyIdx].start,
		bodyEnd:   sc.lines[valEnd-1].end,
	}

	firstContent := -1
	for j := keyIdx + 1; j < valEnd; j++ {
		if sc.lines[j].kind == kindContent {
			firstContent = j
			break
		}
	}
	if firstContent >= 0 &&
		sc.lines[firstContent].indent > indent &&
		!isSeqItem(sc.lines[firstContent].text) {
		childIndent := sc.lines[firstContent].indent
		child, next := parseMapping(doc, sc, keyIdx+1, valEnd, childIndent)
		// A mapping that doesn't cover the whole value isn't one the parser
		// understands. The value is then kept as is, since the lines after
		// the mapping would otherwise belong to no entry and be lost. Only
		// blank and comment lines may follow the mapping: they are written
		// after its entries.
		if len(child.entries) > 0 && onlyTrivia(sc, next, valEnd) {
			e.child = child
			e.childStart = sc.lines[keyIdx+1].start
			e.childEnd = e.bodyEnd
			if next < valEnd {
				e.childEnd = sc.lines[next].start
			}
		}
	}
	return e
}

func onlyTrivia(sc *scanned, lo, hi int) bool {
	for i := lo; i < hi; i++ {
		if sc.lines[i].kind != kindTrivia {
			return false
		}
	}
	return true
}

// isComment reports whether a line is a comment line, as opposed to a blank
// line.
func isComment(l srcLine) bool {
	return l.kind == kindTrivia && strings.HasPrefix(strings.TrimLeft(l.text, " "), "#")
}

func isSeqItem(text string) bool {
	s := strings.TrimLeft(text, " ")
	return s == "-" || strings.HasPrefix(s, "- ")
}

// parseKey extracts the key of a mapping-entry line for lookup. Quoted
// keys are unwrapped; plain keys are returned trimmed of surrounding
// whitespace.
func parseKey(text string) string {
	s := strings.TrimLeft(text, " ")
	if s == "" {
		return ""
	}
	if s[0] == '"' || s[0] == '\'' {
		if end := closeQuoteIndex(s, 0); end > 0 {
			return unquoteKey(s[:end+1])
		}
		return s
	}
	if i := keyEnd(s); i >= 0 {
		return strings.TrimRight(s[:i], " ")
	}
	return strings.TrimRight(s, " ")
}

// keyEnd returns the index of the ":" that ends the plain key that s starts
// with, or -1 if there is none. A quote in a plain key (it's) is a character of
// it. Only in a flow collection (a complex key such as [a, 'b: c']) does one
// start a quoted scalar, where a scalar starts: after one of [ { , : ?.
func keyEnd(s string) int {
	depth := 0
	inq := false
	var qc byte
	var prev byte // the last character outside a quoted scalar that is not a blank
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inq {
			if c == qc {
				inq = false
				prev = c
			}
			continue
		}
		switch c {
		case ' ', '\t':
			continue
		case '\'', '"':
			if depth > 0 && strings.IndexByte("[{,:?", prev) >= 0 {
				inq = true
				qc = c
			}
		case '[', '{':
			depth++
		case ']', '}':
			if depth > 0 {
				depth--
			}
		case ':':
			// A blank ends the key: a space or a tab
			if depth == 0 && (i+1 >= len(s) || s[i+1] == ' ' || s[i+1] == '\t') {
				return i
			}
		}
		prev = c
	}
	return -1
}

// unquoteKey returns the key that a quoted scalar is, with its escapes
// (\U0001F680, \N, \x85) as YAML reads them.
func unquoteKey(tok string) string {
	if len(tok) < 2 {
		return tok
	}
	var key string
	if err := yaml.Unmarshal([]byte(tok), &key); err == nil {
		return key
	}
	inner := tok[1 : len(tok)-1]
	if tok[0] == '\'' {
		return strings.ReplaceAll(inner, "''", "'")
	}
	return strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\n`, "\n", `\t`, "\t").Replace(inner)
}
