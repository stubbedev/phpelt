# Review a change

```sh
phpelt graph --base main > review.md
phpelt graph --base main --report build/coverage.json      # and what the tests ran of it before
phpelt graph --base origin/main --head HEAD \
    --link-template 'https://github.com/OWNER/REPO/blob/{commit}/{path}#L{first}-L{last}'
```

A change of the body of one method gives this page:

```md
## Change

1 body changed. 3 members of other code can lead to that.

### No test ran it before (2)

- `method App\Receipt::has`
- `method App\Receipt::line`

### What changed, the most used first (1)

| Member | Change | Lines | Used by | Of which certain | Entries | Lines tested | Tests |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `method App\Cart::find` | body changed | `src/Cart.php:17-26` | 3 | 3 | 1 | 3 of 4 | 1 |
```

`graph` looks at the project before the change and after it, and tells what deserves a look:
code that did not change though what it uses declares something else or is gone, uses that lead
somewhere else now, routes to an action that is gone, what may use a member without that being known, and
with a report of the code before the change what no test ran. Then come the members that changed, the most
used first, what a framework runs of them, and the code that leads to them. `json` has every member and
use on both sides, in the same order each time.
