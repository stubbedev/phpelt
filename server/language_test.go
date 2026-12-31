package server_test

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

const shop = `<?php
namespace Shop;

/** What has a price. */
interface Priced
{
    /**
     * Tells the price.
     *
     * @param int $count how many
     */
    public function price(int $count = 1): int;
}

abstract class Item implements Priced
{
    /** @var array{name: string, weight: int} */
    public array $data = ['name' => 'x', 'weight' => 2];

    public const LIMIT = 9;

    public function price(int $count = 1): int
    {
        return $count * 2;
    }

    /** @deprecated */
    public static function make(): Book
    {
        return new Book();
    }
}

final class Book extends Item
{
    public function price(int $count = 1): int
    {
        if ($count < 0) {
            throw new \LogicException();
        }
        return parent::price($count) + total([$this]);
    }
}

/** @param list<Priced> $all */
function total(array $all, string ...$more): int
{
    return count($all);
}
`

func shopFiles() map[string]string {
	return map[string]string{
		"composer.json": `{"name": "a/b", "require": {"php": "^8.4"}, "autoload": {"psr-4": {"App\\": "src/"}, "files": ["shop.php"]}}`,
		"shop.php":      shop,
		"src/Other.php": "<?php\nnamespace App;\nuse Shop\\Book;\nclass Other { public function run(Book $b): int { return $b->price(); } }\n",
	}
}

// lines writes places as the file and what the line has there.
func (e *editor) lines(found []protocol.Location) string {
	e.t.Helper()
	var out []string
	for _, l := range found {
		if document.Virtual(document.Path(l.URI)) {
			out = append(out, string(l.URI))
			continue
		}
		name := strings.TrimPrefix(document.Path(l.URI), e.dir+"/")
		text, ok := e.texts[name]
		if !ok {
			text = document.NewText(e.read(name), protocol.PositionEncodingKindUTF16)
		}
		span := text.Span(l.Range)
		out = append(out, fmt.Sprintf("%s:%d %s", path.Base(name), l.Range.Start.Line+1, span.Text(text.Src)))
	}
	return strings.Join(out, ", ")
}

func (e *editor) spot(name, src string) protocol.TextDocumentPositionParams {
	e.t.Helper()
	at := e.open(name, src)
	return protocol.TextDocumentPositionParams{TextDocument: e.id(name), Position: at}
}

func here(code string) string {
	return "<?php\nnamespace App;\nuse Shop\\Book;\nuse Shop\\Item;\nuse Shop\\Priced;\nfunction here(Book $book, Item $item, Priced $priced): void { " + code + " }\n"
}

func TestWhereNamesLead(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	define := func(at protocol.TextDocumentPositionParams) string {
		return e.lines(request(e, protocol.DefinitionRequest, protocol.DefinitionParams{TextDocument: at.TextDocument, Position: at.Position}).(protocol.Locations))
	}
	declare := func(at protocol.TextDocumentPositionParams) string {
		return e.lines(request(e, protocol.DeclarationRequest, protocol.DeclarationParams{TextDocument: at.TextDocument, Position: at.Position}).(protocol.Locations))
	}
	typed := func(at protocol.TextDocumentPositionParams) string {
		return e.lines(request(e, protocol.TypeDefinitionRequest, protocol.TypeDefinitionParams{TextDocument: at.TextDocument, Position: at.Position}).(protocol.Locations))
	}
	implemented := func(at protocol.TextDocumentPositionParams) string {
		return e.lines(request(e, protocol.ImplementationRequest, protocol.ImplementationParams{TextDocument: at.TextDocument, Position: at.Position}).(protocol.Locations))
	}
	for i, c := range []struct {
		ask        func(protocol.TextDocumentPositionParams) string
		code, want string
	}{
		{define, "$book->pr|ice();", "shop.php:36 price"},
		{define, "$book->price|();", "shop.php:36 price"},
		{define, "$book->data|;", "shop.php:18 data"},
		{define, "echo Bo|ok::LIMIT;", "shop.php:34 Book"},
		{define, "echo Book::LIM|IT;", "shop.php:20 LIMIT"},
		{define, "echo \\Shop\\to|tal([]);", "shop.php:46 total"},
		{define, "$x = 1; echo $|x;", "here.php:6 x"},
		{define, "strl|en('');", "php://builtins/functions/strlen.php"},
		{define, "|;", ""},
		{declare, "$book->pr|ice();", "shop.php:12 price"},
		{typed, "$bo|ok;", "shop.php:34 Book"},
		{define, "/** {@see Book::pr|ice()} */ function f() {}", "shop.php:36 price"},
		{typed, "$x = [Item::make()]; $|x;", "shop.php:34 Book"},
		{implemented, "$priced->pr|ice();", "shop.php:36 price, shop.php:22 price"},
		{implemented, "Pri|ced::class;", "shop.php:34 Book, shop.php:15 Item"},
	} {
		e.t = t
		if got := c.ask(e.spot("src/here.php", here(c.code))); got != c.want {
			t.Errorf("%d %s: %s, want %s", i, c.code, got, c.want)
		}
	}
}

func TestReferences(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	at := e.spot("src/here.php", here("$book->pr|ice(); $x = 1; $x++; echo $x;"))
	found := request(e, protocol.ReferencesRequest, protocol.ReferenceParams{TextDocument: at.TextDocument, Position: at.Position})
	if got := e.lines(found); got != "shop.php:41 price, Other.php:4 price, here.php:6 price" {
		t.Error(got)
	}
	at = e.spot("src/here.php", here("$|x = 1; $x++; echo $x;"))
	var kinds []protocol.DocumentHighlightKind
	for _, h := range request(e, protocol.DocumentHighlightRequest, protocol.DocumentHighlightParams{TextDocument: at.TextDocument, Position: at.Position}) {
		kinds = append(kinds, h.Kind)
	}
	if !slices.Equal(kinds, []protocol.DocumentHighlightKind{protocol.DocumentHighlightKindWrite, protocol.DocumentHighlightKindWrite, protocol.DocumentHighlightKindRead}) {
		t.Error(kinds)
	}
}

func TestSymbols(t *testing.T) {
	can := everything()
	can.TextDocument.DocumentSymbol = &protocol.DocumentSymbolClientCapabilities{HierarchicalDocumentSymbolSupport: true}
	e := edit(t, can, shopFiles())
	var out []string
	for _, s := range request(e, protocol.DocumentSymbolRequest, protocol.DocumentSymbolParams{TextDocument: e.id("shop.php")}).(protocol.DocumentSymbols) {
		out = append(out, s.Name)
		for _, m := range s.Children {
			out = append(out, "."+m.Name)
		}
	}
	if got := strings.Join(out, " "); got != "Priced .price Item .$data .LIMIT .price .make Book .price total" {
		t.Error(got)
	}
	out = nil
	for _, s := range request(e, protocol.WorkspaceSymbolRequest, protocol.WorkspaceSymbolParams{Query: "price"}).(protocol.WorkspaceSymbols) {
		out = append(out, s.ContainerName+" "+s.Name)
		if l, ok := s.Location.(*protocol.Location); !ok || !strings.HasPrefix(e.lines([]protocol.Location{*l}), "shop.php:") {
			t.Error(s.Location)
		}
	}
	if got := strings.Join(out, ", "); got != "Shop\\Book price, Shop\\Item price, Shop\\Priced price, \\Shop\\Priced" && got != "Shop\\Book price, Shop\\Item price, Shop\\Priced price,  Shop\\Priced" {
		t.Error(got)
	}
}

func TestHierarchies(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	at := e.spot("src/here.php", here("$book->pr|ice();"))
	items := request(e, protocol.CallHierarchyPrepareRequest, protocol.CallHierarchyPrepareParams{TextDocument: at.TextDocument, Position: at.Position})
	if len(items) != 1 {
		t.Fatal(items)
	}
	var out []string
	for _, c := range request(e, protocol.CallHierarchyIncomingCallsRequest, protocol.CallHierarchyIncomingCallsParams{Item: items[0]}) {
		out = append(out, fmt.Sprintf("%s %s %d", c.From.Detail, c.From.Name, len(c.FromRanges)))
	}
	if got := strings.Join(out, ", "); got != "App\\Other run 1, App here 1" {
		t.Error(got)
	}
	out = nil
	for _, c := range request(e, protocol.CallHierarchyOutgoingCallsRequest, protocol.CallHierarchyOutgoingCallsParams{Item: items[0]}) {
		out = append(out, fmt.Sprintf("%s %s %d", c.To.Detail, c.To.Name, len(c.FromRanges)))
	}
	if got := strings.Join(out, ", "); got != "LogicException __construct 1, Shop\\Item price 1, Shop total 1" {
		t.Error(got)
	}
	at = e.spot("src/here.php", here("It|em::class;"))
	types := request(e, protocol.TypeHierarchyPrepareRequest, protocol.TypeHierarchyPrepareParams{TextDocument: at.TextDocument, Position: at.Position})
	if len(types) != 1 {
		t.Fatal(types)
	}
	above := request(e, protocol.TypeHierarchySupertypesRequest, protocol.TypeHierarchySupertypesParams{Item: types[0]})
	below := request(e, protocol.TypeHierarchySubtypesRequest, protocol.TypeHierarchySubtypesParams{Item: types[0]})
	if len(above) != 1 || above[0].Name != "Priced" || len(below) != 1 || below[0].Name != "Book" {
		t.Error(above, below)
	}
}

func TestHover(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	for _, c := range []struct {
		code string
		want []string
	}{
		{"$book->pr|ice();", []string{"public function price(int $count = 1): int", "Tells the price.", "`$count` how many", "Throws `LogicException`"}},
		{"$x = $book->price(); echo $|x;", []string{"int $x"}},
		{"echo 1 +| 2;", []string{"3"}},
		{"Bo|ok::class;", []string{"final class Shop\\Book extends Shop\\Item"}},
		{"echo Book::LI|MIT;", []string{"public const LIMIT = 9"}},
		{"$book->da|ta;", []string{"public array{name: string, weight: int} $data"}},
		{"\\str|len('');", []string{"function strlen(string $string): int"}},
	} {
		at := e.spot("src/here.php", here(c.code))
		found := request(e, protocol.HoverRequest, protocol.HoverParams{TextDocument: at.TextDocument, Position: at.Position})
		text := ""
		if found != nil {
			text = found.Contents.(*protocol.MarkupContent).Value
		}
		for _, want := range c.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s: %q has no %q", c.code, text, want)
			}
		}
	}
}

func TestSignatures(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	for _, c := range []struct {
		code, want string
		active     uint32
	}{
		{"$book->price(|);", "public function price(int $count = 1): int", 0},
		{"$book->price(|", "public function price(int $count = 1): int", 0},
		{"\\Shop\\total([], |", "function Shop\\total(list<Shop\\Priced> $all, string ...$more): int", 1},
		{"\\Shop\\total([], '', '|');", "function Shop\\total(list<Shop\\Priced> $all, string ...$more): int", 1},
		{"\\str_replace(subject: '|');", "function str_replace(", 2},
		{"echo (1 + |2);", "", 0},
	} {
		at := e.spot("src/here.php", here(c.code))
		found := request(e, protocol.SignatureHelpRequest, protocol.SignatureHelpParams{TextDocument: at.TextDocument, Position: at.Position})
		if found == nil {
			if c.want != "" {
				t.Errorf("%s: nothing", c.code)
			}
			continue
		}
		if got := found.Signatures[0]; c.want == "" || !strings.HasPrefix(got.Label, c.want) || *found.ActiveParameter != c.active {
			t.Errorf("%s: %q at %d, want %q at %d", c.code, got.Label, *found.ActiveParameter, c.want, c.active)
		}
	}
}

// complete gives the text once the item with a label is taken, or the labels when there is none.
func (e *editor) complete(name, src, label string) string {
	e.t.Helper()
	at := e.spot(name, src)
	found := request(e, protocol.CompletionRequest, protocol.CompletionParams{TextDocument: at.TextDocument, Position: at.Position}).(*protocol.CompletionList)
	var labels []string
	for _, item := range found.Items {
		labels = append(labels, item.Label)
		if item.Label != label {
			continue
		}
		item = request(e, protocol.CompletionResolveRequest, item)
		edits := append(item.AdditionalTextEdits, *item.TextEdit.(*protocol.TextEdit))
		return e.apply(name, edits)
	}
	return "only " + strings.Join(labels, " ")
}

// apply gives the text of a document with some edits.
func (e *editor) apply(name string, edits []protocol.TextEdit) string {
	e.t.Helper()
	text := e.texts[name]
	slices.SortFunc(edits, func(x, y protocol.TextEdit) int {
		return int(text.Offset(y.Range.Start)) - int(text.Offset(x.Range.Start))
	})
	src := text.Src
	for _, edit := range edits {
		src = src[:text.Offset(edit.Range.Start)] + edit.NewText + src[text.Offset(edit.Range.End):]
	}
	return src
}

func TestCompletion(t *testing.T) {
	can := everything()
	can.TextDocument.Completion = &protocol.CompletionClientCapabilities{CompletionItem: &protocol.ClientCompletionItemOptions{
		SnippetSupport: true, ResolveSupport: &protocol.ClientCompletionItemResolveOptions{Properties: []string{"additionalTextEdits", "documentation"}},
	}}
	e := edit(t, can, shopFiles())
	for _, c := range []struct{ code, label, want string }{
		{"$book->pr|", "price", "$book->price($1)$0"},
		{"$book->|;", "price", "$book->price($1)$0;"},
		{"$book->pr|(1);", "price", "$book->price(1);"},
		{"echo Book::L|;", "LIMIT", "echo Book::LIMIT;"},
		{"echo Book::ma|;", "make", "echo Book::make();"},
		{"echo $bo|;", "$book", "echo $book;"},
		{"echo $|;", "$book", "echo $book;"},
		{"new Oth|", "Other", "new Other"},
		{"$book->price(co|);", "count:", "$book->price(count: );"},
		{"echo $book->data['|'];", "weight", "echo $book->data['weight'];"},
		{"echo $book->data['we|'];", "weight", "echo $book->data['weight'];"},
		{"$sizes = ['max-width' => 1, 'max' => 'a']; echo $sizes['max-|'];", "max-width", "$sizes = ['max-width' => 1, 'max' => 'a']; echo $sizes['max-width'];"},
		{"ret|", "return", "return"},
	} {
		if got := e.complete("src/here.php", here(c.code), c.label); got != here(c.want) {
			t.Errorf("%s: %s", c.code, got)
		}
	}
	got := e.complete("src/free.php", "<?php\nnamespace Free;\n\nnew Boo|\n", "Book")
	if want := "<?php\nnamespace Free;\n\nuse Shop\\Book;\n\nnew Book\n"; got != want {
		t.Error(got)
	}
	got = e.complete("src/free.php", "<?php\nnamespace Free;\n\nnew \\Shop\\Bo|\n", "Book")
	if want := "<?php\nnamespace Free;\n\nnew \\Shop\\Book\n"; got != want {
		t.Error(got)
	}
	for _, c := range []struct{ typed, label, want string }{
		{"list<non-empty-str|>", "non-empty-string", "list<non-empty-string>"},
		{"list<Boo|>", "Book", "list<Book>"},
	} {
		of := func(result string) string {
			return "<?php\nnamespace Shop;\n/**\n * @return " + result + "\n */\nfunction f() {}\n"
		}
		if got := e.complete("src/free.php", of(c.typed), c.label); got != of(c.want) {
			t.Errorf("%s: %s", c.typed, got)
		}
	}
	got = e.complete("src/free.php", "<?php\n/**\n * @para|\n */\nfunction f(int $a) {}\n", "@param")
	if want := "<?php\n/**\n * @param\n */\nfunction f(int $a) {}\n"; got != want {
		t.Error(got)
	}
}
