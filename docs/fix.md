# Fix and simplify

```sh
phpelt fix                          # what has one safe fix
phpelt fix src --rule useless-cast  # only this rule
phpelt fix --check                  # change nothing
```

With `--check` it lists the files that it would change, and exits with 1 if there are any.

## Simpler code

`--simplify` also rewrites code that is right as it is, where that does not change what it does. `analyze` does not
report such code.

```sh
phpelt fix --simplify                        # fixes and simplifications
phpelt fix --rule arrow-function             # only one of them
phpelt fix --simplify --check --format text  # show each one
```

```diff
src/Cart.php:30:36: Write an arrow function [arrow-function]
-        return array_sum(array_map(function (Item $item) {
-            return $item->price;
-        }, $this->items));
+        return array_sum(array_map(fn(Item $item) => $item->price, $this->items));

src/Receipt.php:31:9: Use the condition itself [condition-as-value]
-        if ($this->cart->find($sku) !== null) {
-            return true;
-        }
-
-        return false;
+        return $this->cart->find($sku) !== null;
```

| Rule | Writes |
|---|---|
| `arrow-function` | a closure that only returns something as `fn` |
| `boolean-comparison` | `$a === true` as `$a`, where `$a` is a bool |
| `condition-as-value` | an `if` that gives `true` or `false` as its condition |
| `else-after-exit` | the code of an `else` behind a branch that has left, without the `else` |
| `guard-clause` | a body that is all in an `if` as an early exit |
| `held-value` | a value that a variable has already as the variable |
| `loop-to-function` | a `foreach` as `in_array`, `array_any`, `array_all`, `array_find` or `array_find_key` |
| `negated-comparison` | `!($a === $b)` as `$a !== $b` |
| `nested-if` | an `if` that only has an `if` as one with `&&` |
| `null-coalescing` | `isset($a) ? $a : $b` as `$a ?? $b` |
| `nullsafe` | `$a === null ? null : $a->b` as `$a?->b` |
| `returned-variable` | a variable that is only returned as its value |
| `shared-code` | what all branches begin or end with once, outside of them |
| `short-ternary` | `$a ? $a : $b` as `$a ?: $b` |
| `switch-to-match` | a `switch` that gives a value as a `match` |

The editor offers the same as [refactorings](language-server.md#simpler-code).
