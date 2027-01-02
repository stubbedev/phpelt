# phpelt

PHP Extended Language Tools: analyzes, fixes and formats PHP in the terminal,
and is a language server with every message of the Language Server Protocol
3.18. It reads PHP with [phpkit](https://github.com/stubbedev/phpkit) and runs
the project's code only with `coverage run` and `coverage check`.

## Install

| | |
|---|---|
| With Go | `go install github.com/stubbedev/phpelt@latest` |
| In a project, with Composer | `composer require --dev stubbedev/phpelt`, from the first release on |
| The binary alone | from the [releases](https://github.com/stubbedev/phpelt/releases), for Linux and Windows on x86_64 and arm64 and macOS on arm64, from the first release on |

### With Composer

The package has no binary, but `vendor/bin/phpelt`, which downloads that of its version when it first runs. It checks it
against the checksums of the release and keeps it in the cache directory of the user, for all projects. So
`composer.lock` decides which phpelt runs. It needs PHP 7.4 and Composer 2.2, and no extension but those of Composer.

```sh
composer require --dev stubbedev/phpelt
vendor/bin/phpelt analyze
```

- **Ahead, as in the build of an image:** any run downloads the binary. `PHPELT_BINARY_DIR` names another directory for
  it, which the user that runs phpelt later can read:

  ```dockerfile
  ENV PHPELT_BINARY_DIR=/opt/phpelt
  RUN vendor/bin/phpelt --version
  ```

- **Without the network:** `PHPELT_BINARY` is the path of a binary that is there already, which is run as it is.
  `PHPELT_RELEASES` is the URL of a mirror, which has the files of a release below `v1.2.3/`, `SHA256SUMS` too.
- **Through a proxy:** `https_proxy` and `no_proxy` are obeyed.
- **From a branch** it is refused, as only releases have binaries. `PHPELT_BINARY` can name one that you built.
- **Signals:** with the PHP extension pcntl, the script becomes phpelt. Without it, as on Windows and in the
  `php` images of Docker, phpelt is a process below that of PHP. Ctrl+C reaches both, but on Linux and macOS a signal
  that is sent to PHP alone ends only PHP.

Binaries of older versions stay in the directory, `phpelt/bin` in the cache directory, and may be deleted.

## Commands

| Command | |
|---|---|
| `phpelt analyze [path]...` | report what is wrong, as `text`, `json` or `github` annotations |
| `phpelt fix [path]...` | fix the issues that have one safe fix, or only those of a `--rule`, and with `--simplify` write code simpler |
| `phpelt format [path]...` | format as Pint or mago does; `-` is standard input |
| `phpelt uses [member \| file[:line]]...` | find what uses some code, or what changed, as `text`, `json`, `markdown` or `files` |
| `phpelt graph` | draw what a change reaches, before and after it, as `markdown` for a review or `json` |
| `phpelt coverage check` | run the tests that what changed since the last check reaches, and gate the change |
| `phpelt coverage run -- <command>...` | run the tests and write the report of what each of them ran |
| `phpelt coverage gate <revision>` | tell what a change leaves untested, as `text`, `json` or `markdown` |
| `phpelt coverage merge <report>...` | make one report of the parts of a parallel run |
| `phpelt coverage stitch` | lay a run of some tests over the report of all of them |
| `phpelt coverage impact` | select the tests that a change can reach, as `text`, `json`, `filter` or `commands` |
| `phpelt coverage convert <report>` | write a report as `clover`, `cobertura`, `html` or `lcov`, or as `text`, `crap4j`, `openclover`, `phpunit-xml`, `jsonl` or a `.cov`, as php-code-coverage does |
| `phpelt coverage doctor` | tell whether PHP can write reports, or with `--report` whether one is sound |
| `phpelt lsp` | run the language server |
| `phpelt completion <shell>` | write the completions for a shell |

Without a path a command takes the whole project, which begins at the closest
`composer.json` above. `fix` and `format` change nothing with `--check`.

`fix --simplify` also writes code simpler that is right as it is, as a closure that only returns something into an
arrow function, where that does not change what it does. `analyze` does not report such code.

```sh
phpelt fix --simplify                         # the fixes and all simplifications
phpelt fix --rule arrow-function              # only one of them
phpelt fix --simplify --check --format text   # show each one with its place, rule and edit, or as json
```

| Exit code | |
|---|---|
| 0 | all is well |
| 1 | something was found, `--check` has something to change, reports do not fit together, `coverage impact` selects every test, or a test of `coverage check` fails |
| 2 | the command could not do its work |
| 3 | `coverage run` ran nothing, as PHP cannot measure, `coverage gate` or `check` found nothing but cannot tell of all that changed, or the tests of `coverage check` passed without being measured |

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

A call that may run any of many methods, as one on an interface does, is shown for the 8 nearest of them, with the
number of the others.

The first answer for a project reads all of it. What it finds is kept in the cache directory of the
user, so the next one takes a fraction of a second. After an edit only what rests on that is read, and all again when
the configuration or what Composer installed changed. Every command goes on from what is kept, so none needs a server to
run. Any number of them may run at once, in the same project, in other ones and in worktrees. What nobody asked for in 30
days is removed, as is what is of a directory that is gone.

A use may be written, implied by PHP, or made by a framework, as a route that runs its
action, and is `certain`, `possible` or `by name`. A use of which it is not known what it
is of is listed apart, with the reason. What changed is what git has as different: new
files too, and with `--head` between two commits that need no checkout. A member that is
gone is listed with what used it before.

### Review a change

```sh
phpelt graph --base main > review.md
phpelt graph --base main --report build/coverage.json      # and what the tests ran of it before
phpelt graph --base origin/main --head HEAD \
    --link-template 'https://github.com/OWNER/REPO/blob/{commit}/{path}#L{first}-L{last}'
```

`graph` looks at the project before the change and after it, and tells what deserves a look:
code that did not change though what it uses declares something else or is gone, uses that lead
somewhere else now, routes to an action that is gone, what may use a member without that being known, and
with a report of the code before the change what no test ran. Then come the members that changed, the most
used first, what a framework runs of them, and the code that leads to them. `json` has every member and
use on both sides, in the same order each time.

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

- The reports that PHPUnit is asked for, with `--coverage-html` and its like or `<coverage><report>`,
  are written from the report of the run, in the formats of `coverage convert`. `--coverage-html`
  gives the one page of phpelt, as `index.html` in the directory. This takes a command that names
  `phpunit`, `pest` or `paratest` itself: below `composer test` or a script, PHPUnit finds no driver.

Coming from the package opcov/phpunit, [docs/opcov-phpunit.md](docs/opcov-phpunit.md) has what takes the
place of each part.

`coverage convert` makes the reports for people and other tools of it. With
`--coverage-targeting` a test counts only for what it names with `#[CoversClass]` and
its like, and `--strict-coverage` leaves out the tests that run more, as PHPUnit does. Its `html` is
its own; for that of php-code-coverage, give the `.cov` to `phpcov merge --html`. Each release of
php-code-coverage reads only the `.cov` of its own: `php` for 14.7, `php-14.6`, `php-14.5` for 14.3.5
to 14.5, and `php-12` for 12 and 13.

The formats `phpunit-xml` and `jsonl` are directories, which `-o` names. One that is there
is replaced only if nothing but such a report is in it. A flag that a format has no use
for is an error.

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

### Check every change

```sh
phpelt coverage check                       # in the hook of an editor or an agent
phpelt coverage check --base origin/main
phpelt coverage check -- vendor/bin/pest --parallel
```

This finds what changed since the last check, runs the tests that it can reach, lays them
over the last report and gates the change. Where nothing changed, the last answer is given
again and no PHP starts.

- **The change that is gated** is that since `--base`, or else since the branch began: where it
  went apart from its upstream, or from the default branch where the upstream is its own.
- **Every test runs** at the first check and with `--all`, when the PHP, the command, a
  `--define` or the installed packages are others, and when a change does more than
  `coverage stitch` can lay over the report. The check says why.
- **When a test fails** the exit code is 1, and the next check looks at the same change again.
- **Without the extension** the same tests run, the change is listed with what uses it, and
  the exit code is 3.
- **A command** after `--` runs where every test has to. For some of them the runners of the
  project run with the PHP, its options and the `phpunit.xml` of that command, and with
  nothing else of it.
- **What git ignores** runs every test when it changes, where it sets up the project: `.env`,
  `phpunit.xml`, the INI files of PHP and what else the project is read from. Of other ignored
  files, databases and services the check does not know: use `--all` after those change.

What the tests write goes to standard error, and the answer in `--format` to standard output. The
last report is in the cache directory of the user, or in `--state`. A second check of the
project waits for the first, and one that is killed leaves the last state as it was.

### Run only the tests that a change reaches

```sh
phpelt coverage run -o build/coverage.json -- vendor/bin/phpunit     # on main, once
tests=$(phpelt coverage impact --report build/coverage.json --base main -f filter) || tests=/./
[ -z "$tests" ] || vendor/bin/phpunit --filter "$tests"              # Pest and paratest too
phpelt coverage impact --report build/coverage.json --base main -f commands | sh -e
```

`-f commands` writes the commands of the runners in the project, also of Behat, Codeception
and PHPSpec, one on each line, and those that run every test where that is selected. A test
that its runner cannot run alone runs with all of its file, and a warning says so.

The change is that of `phpelt uses`. The report has to be of the code before it, which is
checked file by file. A test is left out only where the report and the code show that the
change does not reach it.

| Changed | Tests that run |
|---|---|
| only what functions do | those that ran them, and those that lead to them in the code |
| only comments, but those that PHP or a tool reads | none |
| anything else in a measured file: a signature, constant, property, new or removed member | every one |
| a file that is gone or has another name | those that ran it, and those that lead to what names it |
| tests, their data or set-up | the whole test cases, also those that inherit it |
| helpers and base classes that are not measured, and templates | those that lead to them, or every one if none is seen to |
| a new file | those that lead to it, or every one if nothing is seen to use it |
| a measured file that no test loaded | none, or for its declarations those that lead to it |
| any other file, as configuration, `composer.json`, `.env` or images | every one, unless `--ignore` names it |

Code that ran before the first test or between two selects every test, and what a data provider
or the set-up of a class ran selects that class. A test that the report does not have, as it is new or was
skipped, always runs, and so does one that ran nothing that is measured. Without `--report`
the change is listed with what uses it, and every test is selected. `--whole-files` selects
what `coverage stitch` needs. A test that reads the source of other code as text, or depends on
the numbers of its lines, is not seen to depend on it.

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
| `coverage.report` | `"coverage.json"` | the report to show, below the project, or empty for none |
| `coverage.diagnostics` | `true` | hints on what no test reached |
| `simplify.diagnostics` | `false` | hints on code that could be simpler, whose quick fix writes it so |
| `telemetry` | `false` | tell the client how long opening a project took |

### Simpler code in the editor

What `phpelt fix --simplify` does is offered as a refactoring at the cursor and in the selection, and for the whole file
as the source action `source.simplify`, which an editor may also run when it saves. With `simplify.diagnostics` such
code has a hint too.

### Coverage in the editor

The server shows the last report of `phpelt coverage run`, reads it again when it
changes, and costs nothing where there is none:

- lines that no test ran, and outcomes that none had, as hints;
- on hover, how many tests ran the line, and which when they are few;
- above a function, how many tests cover it, which runs them;
- in the margin, what ran, where the editor can draw it.

What is known moves along with the lines while you type. A function with changed
lines is said to have changed since the report. A file that was already another when
the server first saw it has nothing shown but that the report is of another version.

`phpelt.runImpacted` runs the tests that what changed since the report can reach, as
it is saved. With the extension opcov it brings the report up to date; where only a
run of every test could do that, it says so and leaves the report as it was.
A message also names the files of which more tests ran than were asked for, as their
runner cannot run one alone, and those with tests that no suite has, which did not run.

### Editor commands

| Command | |
|---|---|
| `phpelt.reopen` | read all projects again |
| `phpelt.runTest` | run a test with PHPUnit, Pest, Behat, Codeception or PHPSpec, when its lens is chosen |
| `phpelt.runCovering` | run the tests that cover a function, when its lens is chosen |
| `phpelt.runImpacted` | run the tests that what changed since the report or the last commit can reach |
| `phpelt.showLocations` | show the places of a lens |
| `phpelt.uses` | give what `phpelt uses` finds, of `names`, of the member at a `position`, or of what changed |
| `phpelt.graph` | give what `phpelt graph` draws |
| `phpelt.impact` | give what `phpelt coverage impact` selects, with its `filter` |

The last three answer as the commands do with `--format json`, from what the server has read and with
what is not saved yet. They take one object: the `uri` of a file of the project, and if need be
the `depth`, `0` for any, the revision `base` that the change begins at, the path of a `report`, and paths that
are `ignored`.

## Work on it

- What says something about PHP belongs in phpkit. This repository has the
  protocol and the presentation.
- `nix develop` has the tools. `just check` runs all checks, and
  `just generate` writes `protocol/` again from the meta model of the
  specification.
- `just smoke` tries the server in headless Neovim, and `just dist` builds the
  release binaries. Building and publishing the extensions is described for
  [VS Code](docs/vscode-publishing.md) and [Zed](docs/zed-publishing.md), and that of
  [the Composer package](docs/composer-publishing.md) likewise.
- `PHPELT_PLAY=/path/to/project go test -run TypingInAProject ./server` types the
  files of a project into the server.

## License

[MIT](LICENSE).
