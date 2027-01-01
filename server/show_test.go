package server_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stubbedev/phpkit/ast"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

// painted writes tokens as the texts they are of with their kinds.
func (e *editor) painted(name string, data []uint32) string {
	e.t.Helper()
	legend := e.init.Capabilities.SemanticTokensProvider.(*protocol.SemanticTokensOptions).Legend
	text := e.texts[name]
	var out []string
	var at protocol.Position
	for i := 0; i < len(data); i += 5 {
		if data[i] > 0 {
			at.Character = 0
		}
		at.Line += data[i]
		at.Character += data[i+1]
		end := at
		end.Character += data[i+2]
		kinds := []string{legend.TokenTypes[data[i+3]]}
		for m, modifier := range legend.TokenModifiers {
			if data[i+4]&(1<<m) != 0 {
				kinds = append(kinds, modifier)
			}
		}
		out = append(out, text.Span(protocol.Range{Start: at, End: end}).Text(text.Src)+" "+strings.Join(kinds, "."))
	}
	return strings.Join(out, "\n")
}

func augmenting() protocol.ClientCapabilities {
	can := everything()
	can.TextDocument.SemanticTokens = &protocol.SemanticTokensClientCapabilities{AugmentsSyntaxTokens: true}
	return can
}

func TestSemanticTokens(t *testing.T) {
	e := edit(t, augmenting(), shopFiles())
	src := here("$ü = '🐘'; foo: $book->price(count: 1); Item::make(); echo Book::LIMIT, \\strlen(''), \\PHP_EOL; fn ($a) => $a . $ü;")
	e.open("src/here.php", src)
	full := request(e, protocol.SemanticTokensRequest, protocol.SemanticTokensParams{TextDocument: e.id("src/here.php")})
	got := e.painted("src/here.php", full.Data)
	want := `Shop namespace
Book class
here function.declaration
Book class
$book parameter
Item class.abstract
$item parameter
Priced interface
$priced parameter
$ü variable
foo label.declaration
$book parameter
price method
count parameter
Item class.abstract
make method.static.deprecated
Book class
LIMIT property.readonly.static
strlen function.defaultLibrary
PHP_EOL variable.readonly.defaultLibrary
$a parameter
$a parameter
$ü variable`
	for line := range strings.Lines(want) {
		if !strings.Contains(got+"\n", strings.TrimSuffix(line, "\n")+"\n") {
			t.Errorf("%q is not in\n%s", line, got)
		}
	}
	e.replace("src/here.php", "count: 1", "3")
	delta := request(e, protocol.SemanticTokensDeltaRequest, protocol.SemanticTokensDeltaParams{TextDocument: e.id("src/here.php"), PreviousResultID: full.ResultID}).(*protocol.SemanticTokensDelta)
	data := full.Data
	for _, edit := range delta.Edits {
		data = append(append(append([]uint32{}, data[:edit.Start]...), edit.Data...), data[edit.Start+edit.DeleteCount:]...)
		if len(edit.Data) > 10 {
			t.Error(edit)
		}
	}
	anew := request(e, protocol.SemanticTokensRequest, protocol.SemanticTokensParams{TextDocument: e.id("src/here.php")})
	if x, y := e.painted("src/here.php", data), e.painted("src/here.php", anew.Data); x != y {
		t.Errorf("%s\nwant\n%s", x, y)
	}
}

func TestSemanticTokensWithoutOthers(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	e.open("src/here.php", "<?php\n/** a\n * b */\n$x = 'a\nb' + 1;\n")
	full := request(e, protocol.SemanticTokensRequest, protocol.SemanticTokensParams{TextDocument: e.id("src/here.php")})
	want := "/** a comment.documentation\n * b */ comment.documentation\n$x variable\n= operator\n'a string\nb' string\n+ operator\n1 number"
	if got := e.painted("src/here.php", full.Data); got != want {
		t.Error(got)
	}
}

func TestInlayHints(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	src := "<?php\nnamespace App;\nuse Shop\\Book;\nfunction here(Book $b, int $count) { $b->price(2); $b->price($count); str_replace('a', 'b', 'c'); array_map(fn ($x) => $x + 1, [1]); return 1; }\n"
	e.open("src/here.php", src)
	text := e.texts["src/here.php"]
	var edits ast.TextEdits
	for _, h := range request(e, protocol.InlayHintRequest, protocol.InlayHintParams{TextDocument: e.id("src/here.php"), Range: text.All()}) {
		at := text.Offset(h.Position)
		edits = append(edits, ast.TextEdit{Span: ast.Span{Start: at, End: at}, Text: "<" + string(h.Label.(protocol.String)) + ">"})
		h = request(e, protocol.InlayHintResolveRequest, h)
		if parts, ok := h.Label.(protocol.InlayHintLabelParts); ok && parts[0].Location == nil {
			t.Error(h)
		}
	}
	got, err := edits.Apply(src)
	if err != nil {
		t.Fatal(err)
	}
	want := "$b->price(<count:>2); $b->price($count); str_replace(<search:>'a', <replace:>'b', <subject:>'c');"
	if !strings.Contains(got, want) {
		t.Error(got)
	}
	if !strings.Contains(got, "fn (<1>$x)<: 2> =>") {
		t.Error(got)
	}
}

func TestLenses(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	e.open("shop.php", shop)
	titles := func() string {
		var out []string
		for _, l := range request(e, protocol.CodeLensRequest, protocol.CodeLensParams{TextDocument: e.id("shop.php")}) {
			l = request(e, protocol.CodeLensResolveRequest, l)
			text := e.texts["shop.php"]
			out = append(out, text.Span(l.Range).Text(text.Src)+" "+l.Command.Title)
		}
		return strings.Join(out, ", ")
	}
	want := "Priced 3 references, Priced 2 implementations, price 4 references, price 2 implementations, Item 1 reference, Item 1 implementation"
	if got := titles(); !strings.HasPrefix(got, "Priced ") || !strings.Contains(got, "Item 1 reference, Item 1 implementation") {
		t.Errorf("%s, want %s", got, want)
	}
	e.open("src/more.php", "<?php\nfunction more(\\Shop\\Item $i): \\Shop\\Item { return $i; }\n")
	if got := titles(); !strings.Contains(got, "Item 3 references") {
		t.Error(got)
	}
}

func TestFolding(t *testing.T) {
	src := `<?php
namespace A;

use B\C;
use B\D;

// one
// two

/**
 * Doc.
 */
class X
{
    // region Parts
    public array $a = [
        1,
    ];
    // endregion

    public function b(): string
    {
        return <<<EOT
            text {$this->a[0]}
            EOT;
    }
}
`
	want := "4-5 imports, 7-8 comment, 10-12 comment, 13-26 , 15-19 region, 16-17 , 21-25 , 23-24 "
	for _, lines := range []bool{false, true} {
		can := everything()
		can.TextDocument.FoldingRange = &protocol.FoldingRangeClientCapabilities{LineFoldingOnly: lines}
		e := edit(t, can, nil)
		e.open("a.php", src)
		var out []string
		for _, f := range request(e, protocol.FoldingRangeRequest, protocol.FoldingRangeParams{TextDocument: e.id("a.php")}) {
			out = append(out, fmt.Sprintf("%d-%d %s", f.StartLine+1, f.EndLine+1, f.Kind))
		}
		if !lines {
			continue
		}
		if got := strings.Join(out, ", "); got != "4-5 imports, 7-8 comment, 10-12 comment, 14-26 , 15-19 region, 16-17 , 22-25 , 23-24 " {
			t.Errorf("%s, want %s", got, want)
		}
	}
}

func TestSelection(t *testing.T) {
	e := edit(t, everything(), nil)
	at := e.open("a.php", "<?php\nfoo($a, $b->ba|r + 1);\n")
	found := request(e, protocol.SelectionRangeRequest, protocol.SelectionRangeParams{TextDocument: e.id("a.php"), Positions: []protocol.Position{at}})
	var out []string
	text := e.texts["a.php"]
	for r := &found[0]; r != nil; r = r.Parent {
		out = append(out, text.Span(r.Range).Text(text.Src))
	}
	if got := strings.Join(out, "|"); !strings.HasPrefix(got, "bar|$b->bar|$b->bar + 1|") || !strings.Contains(got, "|foo($a, $b->bar + 1);|") {
		t.Error(got)
	}
}

func TestColours(t *testing.T) {
	e := edit(t, everything(), nil)
	e.open("a.php", "<p style='color: #ff0000'><?php\n$a = '#0f08'; $b = 'rgb(0, 0, 255)'; # #fff\n")
	var out []string
	for _, c := range request(e, protocol.DocumentColorRequest, protocol.DocumentColorParams{TextDocument: e.id("a.php")}) {
		p := request(e, protocol.ColorPresentationRequest, protocol.ColorPresentationParams{TextDocument: e.id("a.php"), Color: c.Color, Range: c.Range})
		out = append(out, p[0].Label, p[1].Label)
	}
	if got := strings.Join(out, "; "); got != "#ff0000; rgb(255, 0, 0); #00ff0088; rgba(0, 255, 0, 0.53); #0000ff; rgb(0, 0, 255)" {
		t.Error(got)
	}
}

func TestInlineValues(t *testing.T) {
	e := edit(t, everything(), nil)
	at := e.open("a.php", "<?php\nclass A { public $b; function f($c) { $d = $c + $this->b; $f = fn ($g) => $g;| $e = 1; } }\n")
	var out []string
	for _, v := range request(e, protocol.InlineValueRequest, protocol.InlineValueParams{
		TextDocument: e.id("a.php"), Range: e.texts["a.php"].All(), Context: protocol.InlineValueContext{StoppedLocation: protocol.Range{Start: at, End: at}},
	}) {
		switch v := v.(type) {
		case *protocol.InlineValueVariableLookup:
			out = append(out, v.VariableName)
		case *protocol.InlineValueEvaluatableExpression:
			out = append(out, v.Expression)
		}
	}
	if got := strings.Join(out, " "); got != "$c $d $c $this->b $f" {
		t.Error(got)
	}
}

func TestLinkedTags(t *testing.T) {
	e := edit(t, everything(), nil)
	at := e.open("a.php", "<div><?php if ($a): ?><br><di|v class=\"a>b\">x</div><?php endif ?></div>\n")
	found := request(e, protocol.LinkedEditingRangeRequest, protocol.LinkedEditingRangeParams{TextDocument: e.id("a.php"), Position: at})
	if found == nil || len(found.Ranges) != 2 || found.Ranges[0].Start.Character != 27 || found.Ranges[1].Start.Character != 46 {
		t.Errorf("%+v", found)
	}
}

func TestLinks(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	e.open("src/here.php", "<?php\n// See https://example.org/a(b).\nrequire __DIR__ . '/../shop.php';\nconst D = 'Other';\ninclude __DIR__ . '/' . D . '.php';\n")
	var out []string
	for _, l := range request(e, protocol.DocumentLinkRequest, protocol.DocumentLinkParams{TextDocument: e.id("src/here.php")}) {
		l = request(e, protocol.DocumentLinkResolveRequest, l)
		out = append(out, strings.TrimPrefix(string(l.Target), string(document.URI(e.dir))+"/"))
	}
	if got := strings.Join(out, ", "); got != "https://example.org/a(b, shop.php, src/Other.php" {
		t.Error(got)
	}
}

func TestMonikers(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	for code, want := range map[string]string{
		"$book->pr|ice();": "composer a/b:Shop\\Book::price() scheme export",
		"\\str|len('');":   "php strlen() scheme import",
	} {
		at := e.spot("src/here.php", here(code))
		for _, m := range request(e, protocol.MonikerRequest, protocol.MonikerParams{TextDocument: at.TextDocument, Position: at.Position}) {
			if got := fmt.Sprintf("%s %s %s %s", m.Scheme, m.Identifier, m.Unique, m.Kind); got != want {
				t.Error(got)
			}
		}
	}
}
