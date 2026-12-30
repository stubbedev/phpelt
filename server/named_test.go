package server_test

import (
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/protocol"
)

func laravelFiles() map[string]string {
	return map[string]string{
		"composer.json":                  `{"autoload": {"psr-4": {"App\\": "app/", "Illuminate\\": "vendor/laravel/framework/src/Illuminate/"}, "files": ["vendor/laravel/framework/helpers.php"]}}`,
		"vendor/composer/installed.json": `{"packages": [{"name": "laravel/framework", "install-path": "../laravel/framework"}]}`,
		"vendor/laravel/framework/src/Illuminate/Foundation/Application.php": "<?php\nnamespace Illuminate\\Foundation;\nclass Application { public function registerCoreContainerAliases() { foreach ([] as $key => $aliases) {} } }\n",
		"vendor/laravel/framework/helpers.php":                               "<?php\nfunction config($key = null, $default = null) {}\nfunction view($view = null) {}\nfunction route($name) {}\n",
		"config/app.php":                                                     "<?php\nreturn ['name' => 'Shop', 'mail' => ['from' => 'a@b.c']];\n",
		"resources/views/shop/cart.blade.php":                                "<h1>Cart</h1>\n",
		"routes/web.php":                                                     "<?php\nuse Illuminate\\Support\\Facades\\Route;\nRoute::get('/', fn () => view('shop.cart'))->name('home');\n",
	}
}

func TestNamesOfAFramework(t *testing.T) {
	e := edit(t, everything(), laravelFiles())
	const name = "app/here.php"
	for code, want := range map[string]string{
		"config('app.mail.fr|om');": "app.php:2 'from'",
		"view('shop.c|art');":       "cart.blade.php:1 ",
		"route('ho|me');":           "web.php:3 'home'",
		"strlen('ho|me');":          "",
	} {
		at := e.spot(name, "<?php\n"+code+"\n")
		found := request(e, protocol.DefinitionRequest, protocol.DefinitionParams{TextDocument: at.TextDocument, Position: at.Position}).(protocol.Locations)
		if got := e.lines(found); got != want {
			t.Errorf("%s leads to %q, want %q", code, got, want)
		}
	}
	for _, c := range []struct{ code, label, want string }{
		{"config('app.|');", "app.mail.from", "config('app.mail.from');"},
		{"config('|');", "app.name", "config('app.name');"},
		{"route('h|');", "home", "route('home');"},
		{"view('sh|", "shop.cart", "view('shop.cart"},
	} {
		if got := e.complete(name, "<?php\n"+c.code+"\n", c.label); got != "<?php\n"+c.want+"\n" {
			t.Errorf("%s: %s", c.code, got)
		}
	}
	at := e.spot(name, "<?php\nview('shop.c|art');\n")
	found := request(e, protocol.ReferencesRequest, protocol.ReferenceParams{TextDocument: at.TextDocument, Position: at.Position, Context: protocol.ReferenceContext{IncludeDeclaration: true}})
	if got := e.lines(found); got != "cart.blade.php:1 , here.php:2 shop.cart, web.php:3 shop.cart" {
		t.Error(got)
	}
	shown := request(e, protocol.HoverRequest, protocol.HoverParams{TextDocument: at.TextDocument, Position: at.Position})
	if text := shown.Contents.(*protocol.MarkupContent).Value; !strings.Contains(text, "view `shop.cart` in [cart.blade.php](") {
		t.Error(text)
	}
}
