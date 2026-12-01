package core

import "testing"

func TestEscapeMDX(t *testing.T) {
	// MDX reads < > as JSX and { } as an expression, except in code
	in := "a <name> and (' \" [ ] { }) in `{x} <y>`\n```\nf() { <z> }\n```\n{done}"
	want := "a &lt;name&gt; and (' \" [ ] &#123; &#125;) in `{x} <y>`\n```\nf() { <z> }\n```\n&#123;done&#125;"
	if got := escapeMDX(in); got != want {
		t.Errorf("escapeMDX:\n got %q\nwant %q", got, want)
	}
}
