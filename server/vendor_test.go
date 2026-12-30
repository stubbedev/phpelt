package server_test

import (
	"testing"

	"github.com/stubbedev/phpelt/protocol"
)

const (
	dependency = "vendor/acme/lib/src/Tool.php"
	autoloader = `{"packages": [{"name": "acme/lib", "version": "1.0.0", "install-path": "../acme/lib", "autoload": {"psr-4": {"Acme\\": "src/"}}}]}`
)

func TestDependenciesCanBeRead(t *testing.T) {
	files := shopFiles()
	files["vendor/composer/installed.json"] = autoloader
	files["vendor/composer/autoload_psr4.php"] = "<?php return ['Acme\\\\' => [dirname(__DIR__) . '/acme/lib/src'], 'App\\\\' => [dirname(__DIR__, 2) . '/src']];"
	files["vendor/composer/autoload_classmap.php"] = "<?php return [];"
	files["vendor/composer/autoload_namespaces.php"] = "<?php return [];"
	files["vendor/composer/autoload_real.php"] = "<?php class ComposerAutoloaderInitA {}"
	files["vendor/autoload.php"] = "<?php"
	const src = "<?php\nnamespace Acme;\nclass Tool { public function use(Tool $t): self { $x = $t->use($this); return $x; } }\n"
	files[dependency] = src
	files["src/run.php"] = "<?php\n(new Acme\\Tool)->use(new Acme\\Tool);\n"
	e := edit(t, everything(), files)
	at := e.spot("src/run.php", "<?php\n(new Acme\\Tool)->us|e(new Acme\\Tool);\n")
	found := request(e, protocol.DefinitionRequest, protocol.DefinitionParams{TextDocument: at.TextDocument, Position: at.Position}).(protocol.Locations)
	if e.lines(found) != "Tool.php:3 use" {
		t.Error(e.lines(found))
	}
	inside := e.open(dependency, "<?php\nnamespace Acme;\nclass Tool { public function use(Tool $t): self { $x = $t->u|se($this); return $x; } }\n")
	there := protocol.TextDocumentIdentifier{URI: e.uri(dependency)}
	if found := request(e, protocol.DefinitionRequest, protocol.DefinitionParams{TextDocument: there, Position: inside}).(protocol.Locations); e.lines(found) != "Tool.php:3 use" {
		t.Error(e.lines(found))
	}
	if h := request(e, protocol.HoverRequest, protocol.HoverParams{TextDocument: there, Position: inside}); h == nil {
		t.Error("nothing is told of a dependency")
	}
	if found, _ := diagnosticsOf(e, dependency, ""); found != "" {
		t.Error(found)
	}
}
