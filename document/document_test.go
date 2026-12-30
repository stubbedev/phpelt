package document_test

import (
	"testing"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

func TestURIs(t *testing.T) {
	for path, uri := range map[string]protocol.DocumentURI{
		"/a/b c/d#1.php":                "file:///a/b%20c/d%231.php",
		"/a/æ.php":                      "file:///a/%C3%A6.php",
		"php://builtins/classes/A.php":  "php://builtins/classes/A.php",
		"wordpress://functions/add.php": "wordpress://functions/add.php",
	} {
		if got := document.URI(path); got != uri {
			t.Errorf("%s gives %s and not %s", path, got, uri)
		}
		if got := document.Path(uri); got != path {
			t.Errorf("%s gives %s and not %s", uri, got, path)
		}
	}
	if got := document.Path("file:///a/x%3Ay/../b.php"); got != "/a/b.php" {
		t.Error(got)
	}
}

func at(line, from, to uint32) protocol.Range {
	return protocol.Range{Start: protocol.Position{Line: line, Character: from}, End: protocol.Position{Line: line, Character: to}}
}

func TestChanges(t *testing.T) {
	type change = protocol.TextDocumentContentChangeEvent
	part := func(r protocol.Range, text string) change {
		return &protocol.TextDocumentContentChangePartial{Range: r, Text: text}
	}
	whole := func(text string) change { return &protocol.TextDocumentContentChangeWholeDocument{Text: text} }
	for name, c := range map[string]struct {
		encoding protocol.PositionEncodingKind
		before   string
		changes  []change
		after    string
	}{
		"UTF-16":           {protocol.PositionEncodingKindUTF16, "a😀b\nc", []change{part(at(0, 3, 4), "x")}, "a😀x\nc"},
		"UTF-8":            {protocol.PositionEncodingKindUTF8, "a😀b\nc", []change{part(at(0, 5, 6), "x")}, "a😀x\nc"},
		"UTF-32":           {protocol.PositionEncodingKindUTF32, "a😀b\nc", []change{part(at(0, 2, 3), "x")}, "a😀x\nc"},
		"one after other":  {protocol.PositionEncodingKindUTF16, "ab", []change{part(at(0, 0, 1), "x\n"), part(at(1, 0, 1), "y")}, "x\ny"},
		"whole":            {protocol.PositionEncodingKindUTF16, "ab", []change{part(at(0, 0, 1), "x"), whole("new"), part(at(0, 3, 3), "er")}, "newer"},
		"behind the lines": {protocol.PositionEncodingKindUTF16, "ab\n", []change{part(at(1, 0, 0), "c")}, "ab\nc"},
	} {
		got, err := document.NewText(c.before, c.encoding).Change(c.changes)
		if err != nil || got.Src != c.after {
			t.Errorf("%s: %q, %v", name, got.Src, err)
		}
	}
	if _, err := document.NewText("a", protocol.PositionEncodingKindUTF16).Change([]change{part(at(7, 0, 0), "x")}); err == nil {
		t.Error("a change behind the text is taken")
	}
}
