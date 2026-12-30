# phpelt

PHP Extended Language Tools: analyzes, fixes and formats PHP in the terminal,
and is a language server with every message of the Language Server Protocol
3.18. It reads PHP with [phpkit](https://github.com/stubbedev/phpkit) and runs
the project's code only with `coverage run`.

```sh
go install github.com/stubbedev/phpelt@latest
```

## Commands

| Command | |
|---|---|
| `phpelt analyze [path]...` | report what is wrong, as `text`, `json` or `github` annotations |
| `phpelt fix [path]...` | fix the issues that have one safe fix, or only those of a `--rule` |
| `phpelt fmt [path]...` | format as Pint or mago does; `-` is standard input |
| `phpelt uses [member \| file[:line]]...` | find what uses some code, or what changed, as `text`, `json`, `markdown` or `files` |
| `phpelt coverage run -- <command>...` | run the tests and write the report of what each of them ran |
| `phpelt coverage gate <revision>` | tell what a change leaves untested, as `text`, `json` or `markdown` |
| `phpelt coverage merge <report>...` | make one report of the parts of a parallel run |
| `phpelt coverage stitch` | lay a run of some tests over the report of all of them |
| `phpelt coverage convert <report>` | write a report as `clover`, `cobertura`, `html`, `lcov` or a `.cov` of php-code-coverage |
| `phpelt coverage doctor` | tell whether PHP can write reports, or with `--report` whether one is sound |
| `phpelt lsp` | run the language server |
| `phpelt completion <shell>` | write the completions for a shell |

Without a path a command takes the whole project, which begins at the closest
`composer.json` above. `fix` and `fmt` change nothing with `--check`.

| Exit code | |
|---|---|
| 0 | all is well |
| 1 | something was found, `--check` has something to change, or reports do not fit together |
| 2 | the command could not do its work |
| 3 | `coverage run` ran nothing, as PHP cannot measure, or `coverage gate` found nothing but cannot tell of all that changed |

`coverage run` gives the exit code of the tests where these ran.

Coverage reports are those of the PHP extension
[opcov](https://github.com/stubbedev/opcov), which say of each line, branch and
loop the tests that ran it.

### What uses it

```sh
phpelt uses 'App\Cart::total'             # what uses a member
phpelt uses src/Cart.php:42 --depth 0     # and what uses that in turn, to the end
phpelt uses --base main -f markdown       # what uses all that changed, for a review
git diff -U0 | phpelt uses --diff -
```

A use may be written, implied by PHP, or made by a framework, as a route that runs its
action, and is `certain`, `possible` or `by name`. A use of which it is not known what it
is of is listed apart, with the reason. What changed is what git has as different: new
files too, and with `--head` between two commits that need no checkout. A member that is
gone is listed with what used it before.

### Run the tests

```sh
phpelt coverage run -- vendor/bin/phpunit
phpelt coverage run -o build/coverage.json -- vendor/bin/pest --parallel
phpelt coverage run -d extension=/opt/opcov.so -- composer test
```

PHP has to have the extension; the project needs no package, and its files stay
as they are. What is measured is the `<source>` in `phpunit.xml`, or without one
what `composer.json` loads outside of `autoload-dev`. A report is also written
when tests fail.

- PHPUnit 12 and 13, Pest 4 and 5, paratest and `pest --parallel`: the report has
  each test. Tests that are skipped, incomplete or risky do not count.
- Codeception, PHPSpec, Behat and any other PHP: the report has the whole run
  as one, without tests.
- PHP that a test starts is measured as part of the test. Not measured are PHPT
  tests, `php -n`, a command with its own `-d auto_prepend_file`, and processes
  that are killed.
- The phar of PHPUnit does not tell which test has a process of its own. The report
  has these as what ran outside of the tests, and a warning says how many.

`coverage convert` makes the reports for people and other tools of it. With
`--coverage-targeting` a test counts only for what it names with `#[CoversClass]` and
its like, and `--strict-coverage` leaves out the tests that run more, as PHPUnit does. Its `html` is
its own; for that of php-code-coverage, give the `.cov` to `phpcov merge --html`.

### Check a change

```sh
phpelt coverage gate origin/main
phpelt coverage gate origin/main --report build/coverage.json --format markdown
git diff | phpelt coverage gate --diff -
phpelt coverage gate --files src/Cart.php:10-20,31 --paths 80
```

The gate looks at the functions that a change touches, and at those that use a changed
member (`--depth` says how far). It finds:

- lines that no test ran, and changed files that none loaded;
- outcomes of a branch that no test had: a side of an `if`, `??`, `?->` or `&&`, an arm
  of a `match`, a `catch`;
- loops that no test ran zero times, or none more than once;
- with `--paths`, functions of which tests took too few of the ways through, for a
  report of `coverage run --paths`. `--path-limit` leaves out those with more ways.

What cannot come about by the types that PHP holds code to is listed apart with the
reason. A type that only a docblock gives rules nothing out, and the finding says so.
A fact about the data is said by a comment on the line, with a reason:

```php
foreach ($order->rows as $row) { // phpelt: non-empty every order has a row
$owner = $file->owner ?? $me; // phpelt: impossible CoalesceFallback owner_id is NOT NULL
} // phpelt: impossible fail() always throws
```

The last one is for the closing line of a function. `opcov:` is read like `phpelt:`. A
marker that names nothing, that the types already prove or that a test disproves is a
finding.

The report has to be of the files as they are. Templates are in no report, as PHP runs
what they are compiled to: the gate checks what renders a changed one, and says that it
cannot tell of the template.

### Run only some tests

```sh
git diff main | phpelt coverage stitch --baseline main.json \
  --partial build/coverage.json --diff - -o branch.json
```

`coverage stitch` makes the report of a run of every test from that of `main` and a run
of the tests that a change can reach. It is refused where these are not enough: where
a test that ran a changed file did not run again, or where the change does more than to
run other code in measured functions. `--ignore` names files whose changes reach no test.

What the project says comes from `phpstan.neon` with its baselines, else from
`psalm.xml`, and the PHP version from there or from `composer.json`. The style
is that of `pint.json` or `mago.toml`. `NO_COLOR` and `FORCE_COLOR` are obeyed.

## Language server

```sh
phpelt lsp                 # standard input and output
phpelt lsp --socket 9000
phpelt lsp --pipe /tmp/phpelt.sock
```

### Editors

- [VS Code](editors/vscode): an extension that carries the server.
- [Neovim](docs/editors.md#neovim) 0.11 and later: a configuration to copy.
- [Zed](docs/editors.md#zed): an extension that finds or downloads the server.

[docs/editors.md](docs/editors.md) has the set-up of each and of any other client.
Blade templates work like PHP files, as the language `blade` or by their name. They
are not formatted by Pint, and have no fixes.

### Settings

The client gives them as the section `phpelt`, or as `initializationOptions`.

| Setting | Default | |
|---|---|---|
| `phpVersion` | that of the project | the PHP that the code is for, as `"8.4"` |
| `level` | that of the project | PHPStan level, 0 to 10 |
| `strict`, `psalm` | as the project has it | the rules of phpstan-strict-rules, and those only Psalm has |
| `proof` | `false` | rules that ask for a proof that nothing fails |
| `inferUndeclared` | `true` | read types that are not declared from the code |
| `ownSettings` | `false` | leave `phpstan.neon` and `psalm.xml` unread |
| `formatter` | `auto` | what the project uses, `pint`, `mago` or `none` |
| `onSave.format` | `false` | format before a file is saved |
| `hints.parameterNames`, `hints.parameterTypes`, `hints.returnTypes` | `true` | what is shown within a line |
| `onSave.organizeImports` | `false` | sort imports before a file is saved |
| `hints.variableTypes` | `false` | the types of variables as well |
| `telemetry` | `false` | tell the client how long opening a project took |

### Editor commands

| Command | |
|---|---|
| `phpelt.reopen` | read all projects again |
| `phpelt.runTest` | run a test with Pest or PHPUnit, when its lens is chosen |
| `phpelt.showLocations` | show the places of a lens |

## Work on it

- What says something about PHP belongs in phpkit. This repository has the
  protocol and the presentation.
- `nix develop` has the tools. `just check` runs all checks, and
  `just generate` writes `protocol/` again from the meta model of the
  specification.
- `just smoke` tries the server in headless Neovim, and `just dist` builds the
  release binaries. Building and publishing the extensions is described for
  [VS Code](docs/vscode-publishing.md) and [Zed](docs/zed-publishing.md).
- `PHPELT_PLAY=/path/to/project go test -run TypingInAProject ./server` types the
  files of a project into the server.

## License

[MIT](LICENSE).
