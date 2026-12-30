package server_test

import (
	"strings"
	"testing"

	"github.com/stubbedev/phpkit/plugins/laravel/blade"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

const (
	product  = "<?php\nnamespace App;\nclass Product { public string $title = ''; public function price(int $of): float { return 1.0; } }\n"
	template = `<div>
    @php /** @var \App\Product $product */ @endphp
    {{-- #fff
         a note --}}
    @if ($product->title !== '')
        <h1 class="big">{{ $product->title }}</h1>
        {{ $product->absent() }}
    @endif
    @include('shop.cart')
    <x-price :of="$product" :$product/>
    <x-banner/>
</div>
`
)

func TestTemplates(t *testing.T) {
	const name = "resources/views/shop/show.blade.php"
	files := laravelFiles()
	files["app/Product.php"] = product
	files[name] = template
	files["resources/views/components/price.blade.php"] = "<b></b>\n"
	files["app/View/Components/Banner.php"] = "<?php\nnamespace App\\View\\Components;\nclass Banner {}\n"
	e := edit(t, everything(), files)
	uri := e.uri(name)
	say(e, protocol.DidOpenTextDocumentNotification, protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri, LanguageID: blade.Name, Version: 1, Text: template},
	})
	at := func(marked string) protocol.TextDocumentPositionParams {
		before, _, _ := strings.Cut(template, strings.ReplaceAll(marked, "|", ""))
		left, _, _ := strings.Cut(marked, "|")
		return protocol.TextDocumentPositionParams{TextDocument: e.id(name), Position: document.NewText(template, protocol.PositionEncodingKindUTF16).Position(uint32(len(before) + len(left)))}
	}

	t.Run("reports", func(t *testing.T) {
		report := request(e, protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{TextDocument: e.id(name)})
		full, ok := report.(*protocol.RelatedFullDocumentDiagnosticReport)
		if !ok || codes(full.Items) != "non-existent-method" {
			t.Errorf("%+v", report)
		}
	})
	t.Run("hover", func(t *testing.T) {
		p := at("{{ $product->ti|tle")
		shown := request(e, protocol.HoverRequest, protocol.HoverParams{TextDocument: p.TextDocument, Position: p.Position})
		if shown == nil || !strings.Contains(shown.Contents.(*protocol.MarkupContent).Value, "string $title") {
			t.Errorf("%+v", shown)
		}
	})
	t.Run("definition", func(t *testing.T) {
		for marked, want := range map[string]string{"{{ $product->ti|tle": "Product.php:3 title", "@include('shop.c|art": "cart.blade.php:1 ", "<x-pr|ice": "price.blade.php:1 ", "<x-ban|ner": "Banner.php:3 Banner"} {
			p := at(marked)
			found := request(e, protocol.DefinitionRequest, protocol.DefinitionParams{TextDocument: p.TextDocument, Position: p.Position}).(protocol.Locations)
			if got := e.lines(found); got != want {
				t.Errorf("%s leads to %q, want %q", marked, got, want)
			}
		}
	})
	t.Run("rename", func(t *testing.T) {
		p := at("{{ $product->ti|tle")
		change := request(e, protocol.RenameRequest, protocol.RenameParams{TextDocument: p.TextDocument, Position: p.Position, NewName: "name"})
		n := 0
		for _, edits := range change.Changes {
			n += len(edits)
		}
		if n != 3 {
			t.Errorf("%d edits: %+v", n, change)
		}
	})
	t.Run("completion", func(t *testing.T) {
		const typed = "resources/views/typed.blade.php"
		const begun = "@php /** @var \\App\\Product $product */ @endphp\n<p>{{ $product->| }}</p>\n"
		if got := e.complete(typed, begun, "title"); got != strings.Replace(begun, "|", "title", 1) {
			t.Error(got)
		}
		const tag, passed = "<x-pri|\n", "{{ $of->| }}\n"
		if got := e.complete("resources/views/tag.blade.php", tag, "price"); got != strings.Replace(tag, "|", "ce", 1) {
			t.Error(got)
		}
		const class = "<x-ban|\n"
		if got := e.complete("resources/views/class.blade.php", class, "banner"); got != strings.Replace(class, "|", "ner", 1) {
			t.Error(got)
		}
		if got := e.complete("resources/views/components/price.blade.php", passed, "title"); got != strings.Replace(passed, "|", "title", 1) {
			t.Error(got)
		}
	})
	t.Run("folding", func(t *testing.T) {
		var got []string
		for _, fold := range request(e, protocol.FoldingRangeRequest, protocol.FoldingRangeParams{TextDocument: e.id(name)}) {
			got = append(got, strings.TrimSpace(strings.Split(template, "\n")[fold.StartLine]))
		}
		if all := strings.Join(got, ", "); all != "{{-- #fff, @if ($product->title !== '')" {
			t.Error(all)
		}
	})
	t.Run("tokens", func(t *testing.T) {
		found := request(e, protocol.SemanticTokensRequest, protocol.SemanticTokensParams{TextDocument: e.id(name)})
		if found == nil || len(found.Data) == 0 {
			t.Error("nothing is coloured")
		}
	})
	t.Run("linked tags", func(t *testing.T) {
		p := at("<h|1 class")
		if both := request(e, protocol.LinkedEditingRangeRequest, protocol.LinkedEditingRangeParams{TextDocument: p.TextDocument, Position: p.Position}); both == nil || len(both.Ranges) != 2 {
			t.Errorf("%+v", both)
		}
	})
	t.Run("style", func(t *testing.T) {
		if edits := request(e, protocol.DocumentFormattingRequest, protocol.DocumentFormattingParams{TextDocument: e.id(name)}); len(edits) > 0 {
			t.Errorf("%+v", edits)
		}
	})
	t.Run("actions", func(t *testing.T) {
		all := document.NewText(template, protocol.PositionEncodingKindUTF16).All()
		for _, one := range request(e, protocol.CodeActionRequest, protocol.CodeActionParams{TextDocument: e.id(name), Range: all}) {
			t.Errorf("%+v", one)
		}
	})
}
