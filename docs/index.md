---
layout: home
title: phpelt
titleTemplate: Analyze, fix, format and test PHP with one binary

hero:
  name: phpelt
  text: PHP Extended Language Tools
  tagline: Analyze, fix, format and test PHP with one binary, in the terminal and in the editor.
  image:
    src: /logo.svg
    alt: An elephant in the shape of the letter p
  actions:
    - theme: brand
      text: Get started
      link: /getting-started
    - theme: alt
      text: All commands
      link: /commands
    - theme: alt
      text: GitHub
      link: https://github.com/stubbedev/phpelt

features:
  - title: Finds what is wrong
    details: Reads your phpstan.neon or psalm.xml, with its level and baselines, and infers the types that nobody declared.
    link: /analyze
    linkText: Analyze
  - title: Writes it simpler
    details: Fixes what has one safe fix, and turns nested ifs, loops and closures into the short form that does the same.
    link: /fix
    linkText: Fix and simplify
  - title: Knows what uses it
    details: Follows a method through interfaces, routes, containers and templates, and draws a change for its review.
    link: /uses
    linkText: What uses it
  - title: Runs only the tests that matter
    details: Selects the tests that a change can reach, and names the lines, branches and loops that none of them tried.
    link: /check
    linkText: Check every change
  - title: Speaks to your editor
    details: A language server with every message of LSP 3.18, for VS Code, Neovim, Zed and any other client.
    link: /editors
    linkText: Editors
  - title: Formats like your team
    details: Writes code as Pint or mago does, by the configuration that the project has, without installing either.
    link: /format
    linkText: Format
---

## See what is wrong

```text
$ phpelt analyze
src/Receipt.php:17:40: error: property $price accessed on App\Item|null, which might be null [possibly-null-property-access]
1 error in 3 files
```

## Write it simpler

```text
$ phpelt fix --simplify --check --format text
src/Cart.php:30:36: Write an arrow function [arrow-function]
  -        return array_sum(array_map(function (Item $item) {
  -            return $item->price;
  -        }, $this->items));
  +        return array_sum(array_map(fn(Item $item) => $item->price, $this->items));
…
```

## Know what no test tried

```text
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

## Install it

```sh
go install github.com/stubbedev/phpelt@latest
phpelt analyze
```
