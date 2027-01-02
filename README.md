<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/public/wordmark-dark.svg">
    <img src="docs/public/wordmark-light.svg" alt="phpelt" width="320">
  </picture>
</p>

<p align="center">Analyze, fix, format and test PHP with one binary, in the terminal and in the editor.</p>

<p align="center">
  <a href="https://stubbedev.github.io/phpelt/">Documentation</a> ·
  <a href="https://stubbedev.github.io/phpelt/getting-started">Getting started</a> ·
  <a href="https://stubbedev.github.io/phpelt/commands">Commands</a> ·
  <a href="https://stubbedev.github.io/phpelt/editors">Editors</a>
</p>

## Install

```sh
go install github.com/stubbedev/phpelt@latest
```

From the first release on there are also [binaries](https://github.com/stubbedev/phpelt/releases) and a
[Composer package](docs/composer.md): `composer require --dev stubbedev/phpelt`.

There is nothing to set up. phpelt reads the `phpstan.neon` or `psalm.xml`, `pint.json` or `mago.toml` and
`composer.json` that a project has.

## Find what is wrong

```console
$ phpelt analyze
src/Receipt.php:17:40: error: property $price accessed on App\Item|null, which might be null [possibly-null-property-access]
1 error in 3 files
```

```sh
phpelt analyze src --level 9        # some of the project, at another level
phpelt analyze --format github      # annotations on a pull request
```

[More on analyze](docs/analyze.md)

## Fix it, and write it simpler

```console
$ phpelt fix --simplify --check --format text
src/Cart.php:30:36: Write an arrow function [arrow-function]
  -        return array_sum(array_map(function (Item $item) {
  -            return $item->price;
  -        }, $this->items));
  +        return array_sum(array_map(fn(Item $item) => $item->price, $this->items));
…
```

```sh
phpelt fix                          # fix what has one safe fix
phpelt fix --simplify               # and write code simpler that does the same
phpelt format                       # as Pint or mago does
phpelt format --check               # change nothing, and exit with 1 if something would change
```

[More on fix](docs/fix.md) and [format](docs/format.md)

## See what uses it

```console
$ phpelt uses 'App\Cart::find'
uses of:
  src/Cart.php:17-26 method App\Cart::find
used by:
  src/Receipt.php:13-18 method App\Receipt::line [depth 1, certain, not followed]
    line 15: App\Cart::find, written, certain
  src/Receipt.php:29-36 method App\Receipt::has [depth 1, certain, not followed]
    line 31: App\Cart::find, written, certain
1 member used by 2 others, and 0 uses not known, in 3 files
```

```sh
phpelt uses src/Cart.php:42 --depth 0    # the code at a line, and all that leads to it
phpelt uses --base main                  # what uses all that you changed
phpelt graph --base main > review.md     # the change as a page for its review
```

[More on uses](docs/uses.md) and [graph](docs/graph.md)

## Test what you changed

```sh
phpelt coverage check                    # run the tests that the change reaches, and tell what they leave out
phpelt coverage run -- vendor/bin/phpunit
phpelt coverage gate origin/main         # only tell, from the report of the last run
```

```console
$ phpelt coverage gate origin/main
src/Cart.php
  App\Cart::find (lines 17-26)
    uncovered lines: 25
    unseen outcome o3 LoopExit at line 19
    unseen outcome o5 IfFalse at line 20
    loop l0 (Foreach, line 19) never ran zero times; it iterates list<App\Item>
    loop l0 (Foreach, line 19) never ran two or more times
src/Receipt.php
  never loaded by any test: uses App\Cart::find
6 findings, 1 function checked, 1 file that no test loads
```

It works with PHPUnit, Pest and paratest, and needs the PHP extension [opcov](https://github.com/stubbedev/opcov) to
measure. [More on coverage](docs/coverage.md)

## Use it in the editor

`phpelt lsp` is a language server with every message of the Language Server Protocol 3.18, for PHP, Blade and Twig. In
Neovim 0.11 and later:

```lua
vim.lsp.config("phpelt", {
  cmd = { "phpelt", "lsp" },
  filetypes = { "php", "blade", "twig" },
  root_markers = { "composer.json", ".git" },
})
vim.lsp.enable("phpelt")
```

[VS Code, Zed and all settings](docs/editors.md)

## Use it in CI

```yaml
- run: phpelt analyze --format github
- run: phpelt format --check
```

## Work on it

It reads PHP with [phpkit](https://github.com/stubbedev/phpkit). [Development](docs/development.md) tells how to build
and test it.

[MIT](LICENSE)
