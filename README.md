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
| `phpelt coverage run -- <command>...` | run the tests and write the report of what each of them ran |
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
| 3 | `coverage run` ran nothing, as PHP cannot measure |

`coverage run` gives the exit code of the tests where these ran.

Coverage reports are those of the PHP extension
[opcov](https://github.com/stubbedev/opcov), which say of each line, branch and
loop the tests that ran it.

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

`coverage convert` makes the reports for people and other tools of it.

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
