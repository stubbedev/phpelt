# Run the tests

Coverage reports are those of the PHP extension [opcov](https://github.com/stubbedev/opcov), which say of each line,
branch and loop the tests that ran it. `phpelt coverage doctor` tells whether your PHP can write them.

```sh
phpelt coverage run -- vendor/bin/phpunit
phpelt coverage run -o build/coverage.json -- vendor/bin/pest --parallel
phpelt coverage run -d extension=/opt/opcov.so -- composer test
```

PHP has to have the extension; the project needs no package, and its files stay
as they are. What is measured is the `<source>` in `phpunit.xml`, or without one
what `composer.json` loads outside of `autoload-dev`. A report is also written
when tests fail.

## What is measured

- PHPUnit 12 and 13, Pest 4 and 5, paratest and `pest --parallel`: the report has
  each test. Tests that are skipped, incomplete or risky do not count.
- Codeception, PHPSpec, Behat and any other PHP: the report has the whole run
  as one, without tests.
- PHP that a test starts is measured as part of the test. Not measured are PHPT
  tests, `php -n`, a command with its own `-d auto_prepend_file`, and processes
  that are killed.
- The phar of PHPUnit does not tell which test has a process of its own. The report
  has these as what ran outside of the tests, and a warning says how many.
- The reports that PHPUnit is asked for, with `--coverage-html` and its like or `<coverage><report>`,
  are written from the report of the run, in the formats of `coverage convert`. `--coverage-html`
  gives the one page of phpelt, as `index.html` in the directory. This takes a command that names
  `phpunit`, `pest` or `paratest` itself: below `composer test` or a script, PHPUnit finds no driver.

Coming from the package opcov/phpunit, [this page](opcov-phpunit.md) has what takes the place of
each part.

## Reports for people and other tools

```sh
phpelt coverage convert build/coverage.json -f html -o coverage.html
phpelt coverage convert build/coverage.json -f clover -o clover.xml
phpelt coverage convert build/coverage.json -f text
```

```text
 Summary:
  Classes:   50.00% (1/2)
  Methods:   75.00% (3/4)
  Branches:  33.33% (2/6)
  Lines:     88.88% (8/9)
```

The formats are `clover`, `cobertura`, `html`, `lcov`, `text`, `crap4j`, `openclover`, `phpunit-xml`, `jsonl`, and `php`
for a `.cov`.

With `--coverage-targeting` a test counts only for what it names with `#[CoversClass]` and
its like, and `--strict-coverage` leaves out the tests that run more, as PHPUnit does. Its `html` is
its own; for that of php-code-coverage, give the `.cov` to `phpcov merge --html`. Each release of
php-code-coverage reads only the `.cov` of its own: `php` for 14.7, `php-14.6`, `php-14.5` for 14.3.5
to 14.5, and `php-12` for 12 and 13.

The formats `phpunit-xml` and `jsonl` are directories, which `-o` names. One that is there
is replaced only if nothing but such a report is in it. A flag that a format has no use
for is an error.

## Parts of a run

```sh
phpelt coverage merge build/part-*.json -o build/coverage.json
```

`coverage merge` makes one report of the parts that several machines or jobs wrote.
