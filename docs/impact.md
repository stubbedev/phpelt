# Run only the tests that a change reaches

```sh
phpelt coverage run -o build/coverage.json -- vendor/bin/phpunit     # on main, once
tests=$(phpelt coverage impact --report build/coverage.json --base main -f filter) || tests=/./
[ -z "$tests" ] || vendor/bin/phpunit --filter "$tests"              # Pest and paratest too
phpelt coverage impact --report build/coverage.json --base main -f commands | sh -e
```

```text
src/Cart.php [changed]: only what functions do
  lines 17-26, method App\Cart::find: 3 of 4 lines and 2 of 4 outcomes ran, by 1 test
run:
  App\Tests\CartTest::testFindsAnItem
run 1 test and all tests of 0 test cases
```

`-f commands` writes the commands of the runners in the project, also of Behat, Codeception
and PHPSpec, one on each line, and those that run every test where that is selected. A test
that its runner cannot run alone runs with all of its file, and a warning says so.

The change is that of `phpelt uses`. The report has to be of the code before it, which is
checked file by file. A test is left out only where the report and the code show that the
change does not reach it.

## What is selected

| Changed | Tests that run |
|---|---|
| only what functions do | those that ran them, and those that lead to them in the code |
| only comments, but those that PHP or a tool reads | none |
| anything else in a measured file: a signature, constant, property, new or removed member | every one |
| a file that is gone or has another name | those that ran it, and those that lead to what names it |
| tests, their data or set-up | the whole test cases, also those that inherit it |
| helpers and base classes that are not measured, and templates | those that lead to them, or every one if none is seen to |
| a new file | those that lead to it, or every one if nothing is seen to use it |
| a measured file that no test loaded | none, or for its declarations those that lead to it |
| any other file, as configuration, `composer.json`, `.env` or images | every one, unless `--ignore` names it |

Code that ran before the first test or between two selects every test, and what a data provider
or the set-up of a class ran selects that class. A test that the report does not have, as it is new or was
skipped, always runs, and so does one that ran nothing that is measured. Without `--report`
the change is listed with what uses it, and every test is selected. `--whole-files` selects
what `coverage stitch` needs. A test that reads the source of other code as text, or depends on
the numbers of its lines, is not seen to depend on it.

## Keep the report whole

```sh
git diff main | phpelt coverage stitch --baseline main.json \
  --partial build/coverage.json --diff - -o branch.json
```

`coverage stitch` makes the report of a run of every test from that of `main` and a run
of the tests that a change can reach. It is refused where these are not enough: where
a test that ran a changed file did not run again, or where the change does more than to
run other code in measured functions. `--ignore` names files whose changes reach no test.
