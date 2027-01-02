# From opcov/phpunit to phpelt

`phpelt coverage run` does the work of the Composer package opcov/phpunit from
outside of the project. Take the package out of `composer.json`, and its
`<bootstrap class="OpCov\PHPUnit\Extension">` and
`<coverage driver="OpCov\PHPUnit\Driver">` out of `phpunit.xml`. Until then the
first does nothing below phpelt, and a warning names both.

| opcov/phpunit | phpelt |
| --- | --- |
| `vendor/bin/opcov-phpunit vendor/bin/phpunit` | `phpelt coverage run -- vendor/bin/phpunit` |
| `opcov-phpunit -d name=value` | `phpelt coverage run -d name=value` |
| `output` | `-o build/coverage.json` |
| `{TEST_TOKEN}` in `output`, then `opcov merge` | nothing: a parallel run has one report |
| `path_coverage` | `--paths` |
| `root`, `absolute_paths` | nothing: paths are relative to the directory of `composer.json`, and absolute where some of the code is outside of it |
| `OpCov\PHPUnit\Driver` with `--coverage-html` and its like | the same options, or `<coverage><report>`, without the driver; also with PHPUnit 12 |
| `vendor/bin/opcov-cov report.json coverage.cov` | `phpelt coverage convert report.json -f php -o coverage.cov`, or `php-12` and others for older releases |
| `vendor/bin/opcov` | phpelt itself |

What differs:

- A `<source>` with a `prefix`, a `suffix` or a pattern is measured, where the
  launcher refused it. An entry that is not there is a warning.
- Without a `<source>`, what `composer.json` loads is measured.
- A test with a process of its own counts, and so does the PHP that it starts.
- The reports of PHPUnit are written after the run. So `--strict-coverage` leaves
  tests that run too much out of the reports, but does not make them risky.
- `pest --coverage` and its `--min` need a driver. Use `--coverage-text`, or
  `phpelt coverage gate`.
- The tests are measured only below `phpelt coverage run`, not by
  `vendor/bin/phpunit` alone.
