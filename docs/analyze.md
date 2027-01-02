# Analyze

```sh
phpelt analyze                                 # the whole project
phpelt analyze src tests/CartTest.php          # some of it
phpelt analyze --level 9
phpelt analyze --format github                 # annotations in GitHub Actions
phpelt analyze --format json | jq '.[].code'
```

```text
src/Receipt.php:17:40: error: property $price accessed on App\Item|null, which might be null [possibly-null-property-access]
1 error in 3 files
```

Each line has the place, what is wrong, and the rule in brackets.

## Which rules

Level, rules, paths, ignored errors and baselines come from `phpstan.neon`, else from `psalm.xml`. `--no-config` leaves
both unread. Flags add to what the project asks for:

| Flag | |
|---|---|
| `--level 0` to `10`, or `max` | the level of PHPStan |
| `--strict` | the rules of phpstan-strict-rules |
| `--psalm` | the rules that only Psalm has |
| `--proof` | rules that ask for a proof that nothing fails |
| `--php 8.4` | the PHP that the code is for, else that of `composer.json` |

Types that are not declared are read from the code. [The rules](https://github.com/stubbedev/phpkit/blob/main/docs/rules.md)
are listed with their names in PHPStan and Psalm.
