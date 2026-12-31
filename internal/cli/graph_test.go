package cli_test

import (
	"strings"
	"testing"
)

func TestGraph(t *testing.T) {
	vat := edit{path: "src/Vat.php", from: "* self::PERCENT", to: "* 2 * self::PERCENT"}
	gone := edit{path: "src/Cart.php", from: "    public function isEmpty(): bool\n    {\n        return $this->items === [];\n    }\n"}
	total := edit{path: "src/Cart.php", from: "total(): int", to: "total(bool $all = true): int"}
	printer := edit{path: "src/Printer.php", from: "$cart->total()", to: "($cart->isEmpty() ? 0 : 1)"}
	override := edit{path: "app/Services/Report.php", from: "class InheritingReport extends Report\n{\n", to: "class InheritingReport extends Report\n{\n    public function render(): string\n    {\n        return 'inherited';\n    }\n"}
	action := edit{path: "src/Controller/Status.php", from: "function index()", to: "function shows()"}
	for _, c := range []struct {
		name, project string
		edits         []edit
		args          []string
	}{
		{"body", "plain", []edit{vat}, nil},
		{"nothing", "plain", nil, nil},
		{"json", "plain", []edit{gone, printer}, []string{"--format", "json"}},
		{"both", "plain", []edit{gone, printer, {path: "README.md", to: "Two.\n"}}, nil},
		{"signature", "plain", []edit{total}, []string{"--depth", "0"}},
		{"file-gone", "plain", []edit{{path: "src/Free.php", gone: true}}, []string{"--depth", "1"}},
		{"override", "laravel", []edit{override}, nil},
		{"route", "symfony", []edit{action}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := repository(t, c.project)
			head := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
			apply(t, dir, c.edits...)
			args := append([]string{"graph"}, c.args...)
			exit, out, told := run(dir, "", false, args...)
			if exit != 0 || told != "" {
				t.Fatalf("exit %d: %s", exit, told)
			}
			golden(t, "graph-"+c.name, strings.ReplaceAll(out, head, "BASE"))
			if _, again, _ := run(dir, "", false, args...); again != out {
				t.Errorf("another run gives something else: %s", again)
			}
		})
	}
}

func TestGraphOfRevisions(t *testing.T) {
	dir := repository(t, "plain")
	base := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
	path := reportFor(t, dir, "src", plainTests, plainRan())
	apply(t, dir, edit{path: "src/Printer.php", from: "'Label: '", to: "'The label: '"}, edit{path: "src/Free.php", gone: true})
	commit(t, dir)
	head := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
	git(t, dir, "checkout", "--quiet", base)
	exit, out, told := run(dir, "", false, "graph", "--base", base, "--head", head, "--report", path, "--link-template", "https://example.com/{commit}/{path}#L{first}-L{last}")
	if exit != 0 || told != "" {
		t.Fatalf("exit %d: %s", exit, told)
	}
	golden(t, "graph-revisions", strings.NewReplacer(base, "BASE", head, "HEAD").Replace(out))
	if exit, _, told := run(dir, "", false, "graph", "--link-template", "x"); exit != 2 || !strings.Contains(told, "--head") {
		t.Errorf("exit %d: %s", exit, told)
	}
}

func TestGraphOfWhatNoTestLoaded(t *testing.T) {
	dir := repository(t, "plain")
	ran := plainRan()
	delete(ran, "src/Cart.php")
	path := reportFor(t, dir, "src", plainTests, ran)
	apply(t, dir, edit{path: "src/Vat.php", from: "* self::PERCENT", to: "* 2 * self::PERCENT"})
	for _, format := range []string{"markdown", "json"} {
		exit, out, told := run(dir, "", false, "graph", "--report", path, "--format", format)
		if exit != 0 || told != "" {
			t.Fatalf("exit %d: %s", exit, told)
		}
		golden(t, "graph-unloaded-"+format, strings.ReplaceAll(out, strings.TrimSpace(git(t, dir, "rev-parse", "HEAD")), "BASE"))
	}
}
