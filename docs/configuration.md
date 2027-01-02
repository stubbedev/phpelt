# Configuration

phpelt has no configuration file. It reads what the project has:

| | From |
|---|---|
| the project | the closest `composer.json` above, or `--dir` |
| level, rules, paths, baselines | `phpstan.neon`, else `psalm.xml` |
| the PHP that the code is for | there, or `composer.json`, or `--php` |
| the style | `pint.json` or `mago.toml` |
| what coverage measures | the `<source>` of `phpunit.xml`, or what `composer.json` loads outside of `autoload-dev` |

`NO_COLOR` and `FORCE_COLOR` are obeyed.

## Exit codes

| Exit code | |
|---|---|
| 0 | all is well |
| 1 | something was found, `--check` has something to change, reports do not fit together, `coverage impact` selects every test, or a test of `coverage check` fails |
| 2 | the command could not do its work |
| 3 | `coverage run` ran nothing, as PHP cannot measure, `coverage gate` or `check` found nothing but cannot tell of all that changed, or the tests of `coverage check` passed without being measured |

`coverage run` gives the exit code of the tests where these ran.

## What is kept

What a command finds out about a project is kept in the cache directory of the user, so the next one takes a fraction of
a second. It may be deleted at any time. What nobody asked for in 30 days is removed, and so is what is of a directory
that is gone.
