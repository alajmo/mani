package yamledit

// Document is a parsed YAML file that supports lossless structural edits:
// Parse(src) → edits → Bytes() is byte-identical to src outside the edited
// regions. The invariant holds by construction — every unmodified node
// re-emits its original byte span verbatim; only inserted entries are
// rendered.
type Document struct {
	src       []byte
	lines     []srcLine // the lines of src
	eol       string    // newline used when rendering inserted lines
	root      *Mapping
	headEnd   int // src[:headEnd] is a document of only blank and comment lines, written before the root mapping
	tailStart int // src[tailStart:] is trailing trivia after the root mapping

	// bom is set when the source starts with a byte order mark, which is not
	// part of src and is written in front of it
	bom bool
}

// Mapping is an ordered set of block-mapping entries sharing one
// indentation column.
type Mapping struct {
	doc     *Document
	indent  int
	entries []*Entry

	// first is the first entry of the source, which may be removed
	first *Entry
}

// Entry is one `key: value` pair together with the trivia (blank and
// comment lines) directly above it. Values are opaque: yamledit models
// structure only and never interprets a value's bytes.
type Entry struct {
	key string
	doc *Document

	// Existing entries — byte spans into Document.src:
	headStart  int // start of the leading trivia block
	keyStart   int // start of the key line (== end of head trivia)
	bodyEnd    int // end of the value block, including its final terminator
	child      *Mapping
	childStart int // byte offset where the nested mapping begins
	childEnd   int // byte offset where the nested mapping ends

	// Inserted entries:
	inserted bool
	text     string // fully rendered text, including the trailing newline

	// Existing entries whose key line and value are replaced by text
	replaced bool

	// Removed entries that leave trivia behind: src[headStart:keptEnd] is the
	// part of the head trivia that isn't about the entry and stays in place.
	removed bool
	keptEnd int
}
