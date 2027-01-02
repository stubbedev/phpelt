# What uses it

```sh
phpelt uses 'App\Cart::total'             # what uses a member
phpelt uses src/Cart.php:42 --depth 0     # and what uses that in turn, to the end
phpelt uses --base main -f markdown       # what uses all that changed, for a review
git diff -U0 | phpelt uses --diff -
```

```text
uses of:
  src/Cart.php:17-26 method App\Cart::find
used by:
  src/Receipt.php:13-18 method App\Receipt::line [depth 1, certain, not followed]
    line 15: App\Cart::find, written, certain
  src/Receipt.php:29-36 method App\Receipt::has [depth 1, certain, not followed]
    line 31: App\Cart::find, written, certain
1 member used by 2 others, and 0 uses not known, in 3 files
```

## What counts as a use

A use may be written, implied by PHP, or made by a framework, as a route that runs its
action, and is `certain`, `possible` or `by name`. A use of which it is not known what it
is of is listed apart, with the reason. What changed is what git has as different: new
files too, and with `--head` between two commits that need no checkout. A member that is
gone is listed with what used it before.

A call that may run any of many methods, as one on an interface does, is shown for the 8 nearest of them, with the
number of the others.

## How fast

The first answer for a project reads all of it. What it finds is [kept](configuration.md#what-is-kept), so the next one
takes a fraction of a second. After an edit only what rests on that is read, and all again when the configuration or what
Composer installed changed. None of the commands needs a server to run, and any number of them may run at once, in the
same project, in other ones and in worktrees.
