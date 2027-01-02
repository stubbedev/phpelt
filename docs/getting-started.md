# Getting started

phpelt reads a PHP project as it is: there is nothing to set up, no server to start and no code of yours that runs.

## Install

With Go 1.27 or later:

```sh
go install github.com/stubbedev/phpelt@latest
```

From the first release on there is also a [Composer package](composer.md), and the binary alone on the
[release page](https://github.com/stubbedev/phpelt/releases), for Linux and Windows on x86_64 and arm64 and macOS on
arm64.

## Find what is wrong

Run it anywhere in a project that has a `composer.json`:

```sh
phpelt analyze
```

```text
src/Receipt.php:17:40: error: property $price accessed on App\Item|null, which might be null [possibly-null-property-access]
1 error in 3 files
```

A `phpstan.neon` or `psalm.xml` is read, with its level, paths and baselines. More in [Analyze](analyze.md).

## Fix and format it

```sh
phpelt fix                 # what has one safe fix
phpelt fix --simplify      # and write code simpler
phpelt format              # as Pint or mago does
```

Each of them changes nothing with `--check`, and then exits with 1 if it would.

## Ask what a change reaches

```sh
phpelt uses 'App\Cart::find'     # who calls this
phpelt uses --base main          # what uses all that I changed
phpelt graph --base main         # the same as a page for the review
```

## Test only what changed

```sh
phpelt coverage check
```

This runs the tests that your change can reach and tells which of its lines, branches and loops none of them tried.
It needs the PHP extension [opcov](https://github.com/stubbedev/opcov) to measure. Begin with [Run the tests](coverage.md).

## In the editor

`phpelt lsp` is the language server. [Editors](editors.md) has the set-up for VS Code, Neovim, Zed and others.

## In CI

```yaml
- run: phpelt analyze --format github
- run: phpelt format --check
```

`github` reports each issue as an annotation on its line of the pull request.
