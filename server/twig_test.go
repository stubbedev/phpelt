package server_test

import (
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/protocol"
)

const orderTemplate = `{% extends 'base.html.twig' %}
{% import 'forms.html.twig' as forms %}{{ forms.field('a') }}
{% block head %}{% endblock %}
{{ order.number|price }} {{ order.numbr }}
`

func twigFiles() map[string]string {
	return map[string]string{
		"composer.json":                  `{"autoload": {"psr-4": {"App\\": "src/", "Twig\\": "vendor/twig/"}}}`,
		"vendor/composer/installed.json": `{"packages": [{"name": "twig/twig", "install-path": "../twig"}, {"name": "symfony/twig-bundle", "install-path": "../symfony/twig-bundle", "require": {"twig/twig": "^3"}}]}`,
		"vendor/twig/Environment.php":    "<?php\nnamespace Twig;\nclass Environment { public function render(string $name, array $context = []): string { return ''; } }\n",
		"vendor/twig/TwigFilter.php":     "<?php\nnamespace Twig;\nclass TwigFilter { public function __construct(string $name, mixed $callable = null, array $options = []) {} }\n",
		"src/Order.php":                  "<?php\nnamespace App;\nclass Order {\n    public function getNumber(): int { return 1; }\n    public function at(int $line): string { return ''; }\n}\n",
		"src/Page.php":                   "<?php\nnamespace App;\nclass Page {\n    public function show(\\Twig\\Environment $twig): string { return $twig->render('shop/order.html.twig', ['order' => new Order()]); }\n    public function filters(): array { return [new \\Twig\\TwigFilter('price', [self::class, 'price'])]; }\n    public static function price(int $cents): string { return ''; }\n}\n",
		"templates/base.html.twig":       "<b></b>\n{% block head %}{% endblock %}\n",
		"templates/forms.html.twig":      "\n{% macro field(name) %}{{ name }}{% endmacro %}\n",
		"templates/shop/order.html.twig": orderTemplate,
		"elsewhere/none.html.twig":       "{{ order.number }}\n",
	}
}

func TestTwig(t *testing.T) {
	const name = "templates/shop/order.html.twig"
	can := everything()
	can.TextDocument.Completion = &protocol.CompletionClientCapabilities{CompletionItem: &protocol.ClientCompletionItemOptions{SnippetSupport: true}}
	e := edit(t, can, twigFiles())
	before := func(name, src, after string) protocol.TextDocumentPositionParams {
		return e.spot(name, strings.Replace(src, after, "|"+after, 1))
	}

	t.Run("reports", func(t *testing.T) {
		if got, _ := diagnosticsOf(e, name, ""); got != "non-existent-property" {
			t.Error(got)
		}
	})
	t.Run("definition", func(t *testing.T) {
		for after, want := range map[string]string{"number|": "Order.php:4 getNumber", "base.html": "base.html.twig:1 ", "field('a": "forms.html.twig:2 field", "head %}": "base.html.twig:2 head, order.html.twig:3 head"} {
			at := before(name, orderTemplate, after)
			found := request(e, protocol.DefinitionRequest, protocol.DefinitionParams{TextDocument: at.TextDocument, Position: at.Position}).(protocol.Locations)
			if got := e.lines(found); got != want {
				t.Errorf("%s leads to %q, want %q", after, got, want)
			}
		}
	})
	t.Run("rename", func(t *testing.T) {
		at := before(name, orderTemplate, "number|")
		prepared := request(e, protocol.PrepareRenameRequest, protocol.PrepareRenameParams{TextDocument: at.TextDocument, Position: at.Position})
		if shown, ok := prepared.(*protocol.PrepareRenamePlaceholder); !ok || shown.Placeholder != "number" {
			t.Errorf("%+v", prepared)
		}
		changed := e.after(request(e, protocol.RenameRequest, protocol.RenameParams{TextDocument: at.TextDocument, Position: at.Position, NewName: "code"}))
		if !strings.Contains(changed["src/Order.php"], "function getCode()") || !strings.Contains(changed[name], "{{ order.code|price }}") {
			t.Errorf("%q", changed)
		}
	})
	t.Run("rename a macro", func(t *testing.T) {
		at := before(name, orderTemplate, "field('a')")
		changed := e.after(request(e, protocol.RenameRequest, protocol.RenameParams{TextDocument: at.TextDocument, Position: at.Position, NewName: "input"}))
		if !strings.Contains(changed["templates/forms.html.twig"], "macro input(") || !strings.Contains(changed[name], "forms.input('a')") {
			t.Errorf("%q", changed)
		}
	})
	t.Run("completion", func(t *testing.T) {
		for _, c := range [][3]string{
			{"{{ order.nu| }}\n", "number", "{{ order.number }}\n"},
			{"{{ order.a| }}\n", "at", "{{ order.at($1)$0 }}\n"},
			{"{{ or| }}\n", "order", "{{ order }}\n"},
			{"{% import 'forms.html.twig' as forms %}{{ forms.fi| }}\n", "field", "{% import 'forms.html.twig' as forms %}{{ forms.field }}\n"},
			{"{% extends 'base.html.twig' %}{{ block('he|') }}\n", "head", "{% extends 'base.html.twig' %}{{ block('head') }}\n"},
			{"{% apply pri| %}{% endapply %}\n", "price", "{% apply price %}{% endapply %}\n"},
			{"{% inclu| %}\n", "include", "{% include %}\n"},
			{"{% set size = {width: 1, height: 2} %}{{ size.wi| }}\n", "width", "{% set size = {width: 1, height: 2} %}{{ size.width }}\n"},
			{"{% set size = {width: 1, height: 2} %}{{ size['he|'] }}\n", "height", "{% set size = {width: 1, height: 2} %}{{ size['height'] }}\n"},
			{"{% import 'forms.html.twig' as forms %}{{ forms.field(na|) }}\n", "name:", "{% import 'forms.html.twig' as forms %}{{ forms.field(name: ) }}\n"},
		} {
			if got := e.complete(name, c[0], c[1]); got != c[2] {
				t.Errorf("%q becomes %q, want %q", c[0], got, c[2])
			}
		}
	})
	t.Run("outside of the directories of templates", func(t *testing.T) {
		at := e.spot("elsewhere/none.html.twig", "{{ order.num|ber }}\n")
		if shown, err := try(e, protocol.HoverRequest, protocol.HoverParams{TextDocument: at.TextDocument, Position: at.Position}); err != nil || shown != nil {
			t.Errorf("%+v, %v", shown, err)
		}
	})
}

func TestWhatProjectsAreMadeOfIsWatched(t *testing.T) {
	const name = "templates/shop/order.html.twig"
	e := edit(t, everything(), twigFiles())
	e.open(name, "{% extends 'base.html.twig' %}\n{% block head %}{% endblock %}\n{% include '@more/none.html.twig' %}\n")
	until(e, protocol.RegistrationRequest, func(p protocol.RegistrationParams) bool {
		for _, r := range p.Registrations {
			var files protocol.DidChangeWatchedFilesRegistrationOptions
			if r.Method != protocol.DidChangeWatchedFilesNotification.Method() || protocol.Unmarshal(r.RegisterOptions, &files) != nil {
				continue
			}
			patterns := map[protocol.GlobPattern]bool{}
			for _, w := range files.Watchers {
				patterns[w.GlobPattern] = true
			}
			if patterns[protocol.Pattern("**/*.twig")] && patterns[protocol.Pattern("**/*.yaml")] && patterns[protocol.Pattern("**/*.php")] {
				return true
			}
		}
		return false
	})
	tell := func(name string) {
		say(e, protocol.DidChangeWatchedFilesNotification, protocol.DidChangeWatchedFilesParams{Changes: []protocol.FileEvent{{URI: e.uri(name), Type: protocol.FileChangeTypeChanged}}})
	}
	leads := func(line, character uint32) func() string {
		return func() string {
			at := protocol.Position{Line: line, Character: character}
			found, _ := request(e, protocol.DefinitionRequest, protocol.DefinitionParams{TextDocument: e.id(name), Position: at}).(protocol.Locations)
			return e.lines(found)
		}
	}
	e.write("templates/base.html.twig", "<b></b>\n\n\n{% block head %}{% endblock %}\n")
	tell("templates/base.html.twig")
	if got, ok := eventually(leads(1, 10), "base.html.twig:4 head, order.html.twig:2 head"); !ok {
		t.Error("a template that changed leads to", got)
	}
	e.write("config/packages/twig.yaml", "twig:\n    paths:\n        elsewhere: more\n")
	tell("config/packages/twig.yaml")
	if got, ok := eventually(leads(2, 15), "none.html.twig:1 "); !ok {
		t.Error("a new directory of templates leads to", got)
	}
}
