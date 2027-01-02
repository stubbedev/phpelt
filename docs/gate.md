# What a change leaves untested

```sh
phpelt coverage gate origin/main
phpelt coverage gate origin/main --report build/coverage.json --format markdown
git diff | phpelt coverage gate --diff -
phpelt coverage gate --files src/Cart.php:10-20,31 --paths 80
```

```text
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

The gate looks at the functions that a change touches, and at those that use a changed
member (`--depth` says how far). It finds:

- lines that no test ran, and changed files that none loaded;
- outcomes of a branch that no test had: a side of an `if`, `??`, `?->` or `&&`, an arm
  of a `match`, a `catch`;
- loops that no test ran zero times, or none more than once;
- with `--paths`, functions of which tests took too few of the ways through, for a
  report of `coverage run --paths`. `--path-limit` leaves out those with more ways.

## What cannot happen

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
