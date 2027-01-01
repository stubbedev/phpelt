package workspace_test

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/workspace"
)

// told counts the changes of a project that brought something.
type told struct{ changes int }

func (*told) Opening(*workspace.Project) {}

func (*told) Opened(*workspace.Project, *workspace.Opened, time.Duration, error) {}

func (t *told) Changed(_ *workspace.Project, files []string, all bool) {
	if len(files) > 0 && !all {
		t.changes++
	}
}

func (*told) Failed(*workspace.Project, error) {}

// working gives a workspace in a directory. Leave ends it, and is done at the end of the test at the latest, before what it writes
// to goes.
func working(t *testing.T, dir string, keeper *workspace.Keeper, heard workspace.Listener) (w *workspace.Workspace, leave func()) {
	t.Helper()
	w = workspace.New(t.Context(), composer.OSHost(), keeper, workspace.Options{}, heard)
	w.Change([]string{dir}, nil)
	leave = func() {
		w.Change(nil, []string{dir})
		w.Wait()
	}
	t.Cleanup(leave)
	return w, leave
}

// TestFilesThatChangeTogetherAreTakenInAtOnce tells of each of many files on its own.
func TestFilesThatChangeTogetherAreTakenInAtOnce(t *testing.T) {
	const files = 40
	dir, heard := place(t), &told{}
	write(t, dir, callers(files))
	w, leave := working(t, dir, nil, heard)
	p := w.Of(filepath.Join(dir, "src", "caller0.php"))
	if _, _, err := p.At(t.Context(), p.Taken()); err != nil {
		t.Fatal(err)
	}
	others := map[string]string{}
	for i := range files {
		others[fmt.Sprintf("src/caller%d.php", i)] = fmt.Sprintf("<?php\nfunction other%d(): void {}\n", i)
	}
	write(t, dir, others)
	for name := range others {
		p.Read(filepath.Join(dir, name))
	}
	now, _, err := p.At(t.Context(), p.Taken())
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range others {
		if src, err := now.Source(filepath.Join(dir, name)); err != nil || src != want {
			t.Error(name, src, err)
		}
	}
	leave()
	if heard.changes != 1 {
		t.Error(heard.changes, "updates")
	}
}

// shouting is an application of Laravel that uses a macro which its provider has.
func shouting() map[string]string {
	return map[string]string{
		"composer.json":                                                        `{"require": {"laravel/framework": "*"}, "autoload": {"psr-4": {"App\\": "app/"}}}`,
		"vendor/composer/installed.json":                                       `{"packages": [{"name": "laravel/framework"}]}`,
		"vendor/composer/autoload_namespaces.php":                              "<?php\nreturn [];\n",
		"vendor/composer/autoload_classmap.php":                                "<?php\nreturn [];\n",
		"vendor/composer/autoload_real.php":                                    "<?php\nclass ComposerAutoloaderInitShouting {}\n",
		"vendor/composer/autoload_psr4.php":                                    "<?php\nreturn ['Illuminate\\\\' => [__DIR__ . '/../laravel/framework/src/Illuminate'], 'App\\\\' => [__DIR__ . '/../../app']];\n",
		"vendor/laravel/framework/src/Illuminate/Foundation/Application.php":   "<?php\nnamespace Illuminate\\Foundation;\nclass Application { public function registerCoreContainerAliases(): void { foreach ([] as $key => $aliases) {} } }\n",
		"vendor/laravel/framework/src/Illuminate/Support/ServiceProvider.php":  "<?php\nnamespace Illuminate\\Support;\nabstract class ServiceProvider {}\n",
		"vendor/laravel/framework/src/Illuminate/Support/Str.php":              "<?php\nnamespace Illuminate\\Support;\nclass Str { use Traits\\Macroable; }\n",
		"vendor/laravel/framework/src/Illuminate/Support/Traits/Macroable.php": "<?php\nnamespace Illuminate\\Support\\Traits;\ntrait Macroable { public static function macro(string $name, callable $macro): void {} }\n",
		providing: provider("shout"),
		asking:    "<?php\nnamespace App;\nfunction asked(): string { return \\Illuminate\\Support\\Str::shout('x'); }\n",
	}
}

const (
	providing = "app/Providers/AppServiceProvider.php"
	asking    = "app/asked.php"
)

func provider(macro string) string {
	return "<?php\nnamespace App\\Providers;\nuse Illuminate\\Support\\Str;\nclass AppServiceProvider extends \\Illuminate\\Support\\ServiceProvider\n{\n    public function boot(): void { Str::macro('" + macro + "', fn (string $of): string => $of); }\n}\n"
}

// TestPluginsLookAgainIntoWhatIsSaved changes what the plugin of Laravel reads on the disk, in a file that is worked in and in one that
// is not.
func TestPluginsLookAgainIntoWhatIsSaved(t *testing.T) {
	for name, open := range map[string]bool{"open": true, "closed": false} {
		t.Run(name, func(t *testing.T) {
			dir := place(t)
			write(t, dir, shouting())
			w, _ := working(t, dir, keeperIn(t, place(t)), &told{})
			path, p := filepath.Join(dir, providing), w.Of(filepath.Join(dir, providing))
			unknown := func(what string, want int) {
				t.Helper()
				now, _, err := p.At(t.Context(), p.Taken())
				if err != nil {
					t.Fatal(err)
				}
				var found []string
				if err := now.Session.Issues(filepath.Join(dir, asking), func(_ string, issues []analyzer.Issue) {
					for i := range issues {
						found = append(found, issues[i].Message())
					}
				}); err != nil {
					t.Fatal(err)
				}
				if len(found) != want {
					t.Error(what, found)
				}
			}
			unknown("as it was", 0)
			if open {
				p.Set(path, provider("shout"))
			}
			for _, step := range []struct {
				macro string
				want  int
			}{{"whisper", 1}, {"shout", 0}} {
				write(t, dir, map[string]string{providing: provider(step.macro)})
				if open {
					p.Set(path, provider(step.macro))
					p.Saved(path)
				} else {
					p.Read(path)
				}
				unknown(step.macro, step.want)
			}
		})
	}
}
