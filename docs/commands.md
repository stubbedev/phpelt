# All commands

This page is the help of the commands, as `--help` writes it. The tests write it: `just reference`.

## phpelt

```text
phpelt, PHP Extended Language Tools, analyzes, fixes and formats PHP,
and is a language server for editors.

It reads the configuration that a project has for PHPStan, Psalm, Pint or mago,
and runs the code of the project only with "coverage run" and "coverage check".

Exit codes:
  0  all is well
  1  something was found
  2  the command could not do its work

coverage run gives the exit code of the tests, or 3 where PHP cannot measure. coverage gate
gives 3 where it found nothing, but cannot tell of all that changed, and so does coverage
check, also where the tests pass and PHP cannot measure.

Usage:
  phpelt [flags]
  phpelt [command]

Code:
  analyze     Report what is wrong in the code
  fix         Fix what has one safe fix
  format      Format the code as Pint or mago does
  graph       Draw what a change reaches, before and after it, for a review
  uses        Find what uses some code, or what changed

Coverage:
  coverage    Work with the reports of what tests ran

Editor:
  lsp         Run the language server

Flags:
  -h, --help   help for phpelt

Use "phpelt [command] --help" for more information about a command.
```

## phpelt analyze

```text
Report what is wrong in the code of a project, or in some of its files and
directories.

Level, rules, paths and baselines are those of phpstan.neon or psalm.xml.

Usage:
  phpelt analyze [path]... [flags]

Aliases:
  analyze, analyse

Examples:
  phpelt analyze
  phpelt analyze src tests/CartTest.php --level 9
  phpelt analyze --format github

Flags:
  -d, --dir directory   the directory of the project (default: the closest one above with a composer.json)
  -f, --format string   how to report: text, json, github (default "text")
  -h, --help            help for analyze
  -l, --level level     the PHPStan level, 0 to 10 or max (default: that of the project)
      --no-config       leave phpstan.neon and psalm.xml unread
      --php version     the version of PHP that the code is for (default: that of the project)
      --proof           add the rules that ask for a proof that nothing fails
      --psalm           add the rules that only Psalm has
      --strict          add the rules of phpstan-strict-rules
```

## phpelt coverage

```text
Work with the reports that the extension opcov writes of a test run, which say of
each line, branch and loop the tests that ran it.

Usage:
  phpelt coverage [flags]
  phpelt coverage [command]

Available Commands:
  check       Run the tests that what changed since the last check reaches, and gate the change
  convert     Write a report in the format of another tool
  doctor      Tell whether PHP can write reports, or whether a report is sound
  gate        Tell what a change leaves untested
  impact      Select the tests that a change can reach
  merge       Make one report of the parts of a run
  run         Run the tests and write the report of what they ran
  stitch      Lay a run of some tests over the report of all of them

Flags:
  -h, --help   help for coverage

Use "phpelt coverage [command] --help" for more information about a command.
```

## phpelt coverage check

```text
Check the code as it is on disk, in one command for the hook of an editor or an agent:
find what changed since the last check, run the tests that this can reach, lay them over
the report of the last check, and tell what the change leaves untested as coverage gate
does. Where nothing changed, the last answer is given again and no PHP starts.

The first check runs every test, and so does one where the last report does not tell
which tests a change reaches, or where other packages, another PHP or other settings are
there, as in .env or an INI file; it says why. Of other files that git ignores, databases
and services it does not know: run every test after those change with --all.

What is gated is what changed since the branch went apart from its upstream, or from the
default branch where that is its own, or from --base.

When a test fails, the check ends there, and the next one looks at the same change again.
Without the extension opcov the same tests run, and the change is listed with what uses it.

Tests run with the runners that the project has. A <command> is run in their place where
every test has to run, from the directory of the project. For some of them its PHP, the
options of that and its phpunit.xml are used, and nothing else of it.

What is known of the last check is in the cache directory of the user, or in --state.

The exit code is 0 when nothing is left open, 1 when something is or a test fails, 2 when
the check could not do its work, and 3 when the tests pass and coverage was not checked,
or not of all that changed.

Usage:
  phpelt coverage check [flags] [-- <command>...]

Examples:
  phpelt coverage check
  phpelt coverage check --base origin/main --ignore docs
  phpelt coverage check -- vendor/bin/pest --parallel

Flags:
      --all                run every test
      --base revision      gate what changed since this revision of git (default: where the branch began)
      --define setting     a setting for every PHP of the run, as name=value, which may be given again
      --depth uses         how many uses to follow from a changed member, or 0 to gate only what changed (default 1)
  -d, --dir directory      the directory of the project (default: the closest one above with a composer.json)
  -f, --format string      how to report: text, json, markdown (default "text")
  -h, --help               help for check
      --ignore directory   a file or directory that no test depends on, which may be given again
      --php version        the version of PHP that the code is for (default: that of the project)
      --state directory    keep what is known of the last check in this directory
```

## phpelt coverage convert

```text
Write a report in the format of another tool. Its counts are numbers of tests, and
what ran outside every test, as a bootstrap or a data provider, is not counted.

What @codeCoverageIgnore and its like leave out is not in the result. That takes
the sources as they were when the report was written, as HTML does.

The formats text, crap4j, openclover, phpunit-xml and jsonl are the reports that
PHPUnit 13 writes with php-code-coverage 14, and php is its .cov, from which phpcov
makes its reports. Each release reads only its own .cov: php is that of 14.7,
php-14.6 that of 14.6, php-14.5 that of 14.3.5 to 14.5, and php-12 that of 12 and 13.
All of these need the sources. The time in them is that of the Unix epoch, for the same
report to give the same result.

The formats phpunit-xml and jsonl are directories, which --output names. One that is
there is replaced if nothing but such a report is in it. The format text has colours
on a terminal, and elsewhere with FORCE_COLOR=1.

A report has all that each test ran. With --coverage-targeting only the code that a
test names with #[CoversClass] and its like counts for it. That takes the tests as
they were when the report was written.

Usage:
  phpelt coverage convert <report> [flags]

Examples:
  phpelt coverage convert build/coverage.json --format clover -o build/clover.xml
  phpelt coverage convert build/coverage.json --format html -o build/coverage.html

Flags:
      --coverage-filter directory          convert only the files in this directory, which may be given again
      --coverage-targeting                 count for each test only the code that it names, as PHPUnit does
      --crap4j-threshold index             the CRAP index from which a method is crap, for crap4j (default 30)
  -d, --dir directory                      the directory of the project (default: the closest one above with a composer.json)
      --disable-coverage-ignore            count what annotations leave out as well
      --exclude-source-from-xml-coverage   leave the sources out, for phpunit-xml
  -f, --format string                      the format to write: clover, cobertura, html, lcov, text, crap4j, openclover, phpunit-xml, jsonl, php, php-14.6, php-14.5, php-12
  -h, --help                               help for convert
      --high-lower-bound percentage        colour coverage from this percentage on as high, for text (default 90)
      --ignore-deprecated-code             leave out what is marked @deprecated as well, for text, crap4j, openclover, phpunit-xml, jsonl, php, php-14.6, php-14.5, php-12
      --low-upper-bound percentage         colour coverage up to this percentage as low, for text (default 50)
      --only-summary-for-coverage-text     write only the summary, for text
  -o, --output file                        write to this file (default: standard output)
      --path-coverage                      count the paths through functions as well, for text, crap4j, phpunit-xml, php, php-14.6, php-14.5, php-12
      --php version                        the version of PHP that the code is for (default: that of the project)
      --show-uncovered-for-coverage-text   list the classes that no test ran as well, for text
      --strict-coverage                    leave out the tests that run code which they do not name
```

## phpelt coverage doctor

```text
Tell whether a PHP loads the extension opcov, whether that fits the PHP and this
phpelt, and whether it measures a small file as it should. PHP runs with its own
settings, and no code of the project.

With --report, tell whether a report keeps to its format, whether the sources are those
that ran, and whether the functions, branches and loops in it are found in them. For one
that is not found, "coverage gate" cannot tell that a test need not take it.

Usage:
  phpelt coverage doctor [flags]

Examples:
  phpelt coverage doctor
  phpelt coverage doctor --php /usr/bin/php8.5
  phpelt coverage doctor --report build/coverage.json

Flags:
  -f, --format string   how to report: text, json (default "text")
  -h, --help            help for doctor
      --php binary      the binary of PHP to look at (default "php")
      --report file     look at this file instead, a report
```

## phpelt coverage gate

```text
Tell what the tests leave open in the functions that a change touches: lines that
none ran, outcomes of a branch that none had, loops that none ran zero times or more
than once, and changed files that none loaded. Functions that use a changed member
are checked as well.

The change is what is new since the Git revision <before> parted from <after>, or
from the files as they are. Or it is a --diff, or --files. The report has to be of
the files as they are.

What cannot come about by the types that PHP itself holds code to is listed apart,
and so is what a comment on the line rules out by a fact about the data:

  foreach ($rows as $row) { // phpelt: non-empty every order has a row
  $owner = $file->owner ?? $me; // phpelt: impossible CoalesceFallback owner_id is NOT NULL
  } // phpelt: impossible fail() always throws

The exit code is 0 when nothing is left open, 1 when something is, and 3 when nothing
was found but the report cannot tell of all that changed, as of a template.

Usage:
  phpelt coverage gate [<before> [<after>]] [flags]

Examples:
  phpelt coverage gate origin/main
  phpelt coverage gate origin/main --report build/coverage.json --format markdown
  git diff | phpelt coverage gate --diff -
  phpelt coverage gate --files src/Cart.php:10-20,31 --paths 80

Flags:
      --depth uses            how many uses to follow from a changed member, or 0 to check only what changed (default 1)
      --diff diff             a unified diff up to the files as they are now, or - for standard input
  -d, --dir directory         the directory of the project (default: the closest one above with a composer.json)
      --files path:10-20,31   a file to check, or some lines of it as path:10-20,31, or @list for a file with such lines; may be given again
  -f, --format string         how to report: text, json, markdown (default "text")
  -h, --help                  help for gate
      --path-limit ways       do not hold a function with more than so many ways to --paths
      --paths percentage      the percentage of the ways through a function that tests have to take, for a report with paths
      --php version           the version of PHP that the code is for (default: that of the project)
      --report report         the report of the tests (default "coverage.json")
      --root directory        the directory that paths of changed files are relative to (default: the current one)
      --strip paths           how many directories to take off the paths of the diff, as patch -p does (default 1)
```

## phpelt coverage impact

```text
Select the tests to run for a change, from the report of a run of all tests before it
and from the code. A test is left out only where these show that the change does not
reach it. What is not known selects more tests, up to every one, with the reason.

The change is what git has as different between the files on disk and the last commit,
or the commit where they went apart from --base. New files are part of it unless git
ignores them. With --head it is that of another commit, which is not checked out. With
--diff it is a unified diff that leads to the files on disk.

The report has to be of the code before the change, file by file. Without one, list
what changed with what uses it, up to --depth, and select every test.

The exit code is 1 where every test has to run. The filter is what PHPUnit, Pest and
paratest take as --filter, and nothing where no test has to run. The commands are those
of the runners in the project, one on each line for a shell in its directory, also where every test runs.
A runner that cannot be told to run a test alone runs all of its file.

Usage:
  phpelt coverage impact [flags]

Examples:
  phpelt coverage impact --report build/coverage.json --base main
  tests=$(phpelt coverage impact --report build/coverage.json -f filter) || tests=/./
  [ -z "$tests" ] || vendor/bin/phpunit --filter "$tests"
  phpelt coverage impact --report build/coverage.json -f commands | sh -e

Flags:
      --base revision    take what changed since this revision of git
      --depth number     how many uses to follow one after the other, or 0 for any number (default 2)
      --diff diff        a unified diff up to the files as they are now, or - for standard input
  -d, --dir directory    the directory of the project (default: the closest one above with a composer.json)
  -f, --format string    how to report: text, json, filter, commands (default "text")
      --head revision    take this revision of git in place of the files on disk
  -h, --help             help for impact
      --ignore file      a file or directory that no test depends on, which may be given again
      --php version      the version of PHP that the code is for (default: that of the project)
      --report report    the report of a run of every test before the change
      --root directory   the directory that paths of changed files are relative to (default: the current one)
      --strip paths      how many directories to take off the paths of the diff, as patch -p does (default 1)
      --whole-files      select also what ran any part of a file that changed, as coverage stitch needs
```

## phpelt coverage merge

```text
Make one report of those that the processes of a parallel run wrote. The result is
the report that one process would have written.

Reports of other code, another PHP or other settings are refused.

Usage:
  phpelt coverage merge <report>... [flags]

Examples:
  phpelt coverage merge build/part-*.json -o build/coverage.json

Flags:
  -h, --help          help for merge
  -o, --output file   write to this file (default: standard output)
```

## phpelt coverage run

```text
Run the tests of a project with the extension opcov, and write one report of which
test ran each line, branch and loop. The project needs no package for it, and its
files stay as they are.

The tests of PHPUnit 12 and 13, Pest 4 and 5, paratest and pest --parallel are told
apart, whatever command starts them. What a test starts itself is measured as part
of the test. Any other PHP is one run without tests.

What is measured is the <source> in the phpunit.xml that PHPUnit reads. Without one
it is what composer.json loads, but not what only its autoload-dev does.

Reports that the command or the phpunit.xml asks PHPUnit for, as with --coverage-html
or <coverage><report>, are written from that report, in the formats of coverage
convert. That takes a command that names phpunit, pest or paratest itself.

The exit code is that of the command, and a report is also written when tests fail.
Where PHP cannot measure, nothing is run and the exit code is 3.

Usage:
  phpelt coverage run [flags] -- <command>...

Examples:
  phpelt coverage run -- vendor/bin/phpunit
  phpelt coverage run -o build/coverage.json -- vendor/bin/pest --parallel
  phpelt coverage run -d extension=/opt/opcov.so -- composer test

Flags:
  -c, --configuration directory   the phpunit.xml or its directory (default: the one that the command names or PHPUnit finds)
  -d, --define setting            a setting for every PHP of the run, as name=value, which may be given again
  -h, --help                      help for run
  -o, --output file               write the report to this file (default "coverage.json")
      --paths                     record the way of each call through its function as well
      --php binary                the binary of PHP to use (default: the one that the command names, or php)
```

## phpelt coverage stitch

```text
Make the report that a run of every test would write now, from that of a run before
a change and that of the tests which the change can reach.

It is refused where a test that ran a changed file did not run again, and where
that file ran outside every test.

With a --diff from the code of the baseline up to the files as they are, it is also
refused where the change does more than to run other code in functions that the
baseline measured: where it changes a constant, a signature or a parent class, a file
that is no PHP, or a helper of the tests, unless --ignore has it. A changed file of
tests takes their results out of the baseline. The baseline has to be of the code
that the diff begins from.

Without one, which files changed is told by the sources. A changed constant,
signature or parent class may then reach tests that never ran a line of its file, and
tests that were taken away from a class stay in the report. Neither is found: run
every test after the one, and name the class with --gone for the other.

Usage:
  phpelt coverage stitch [flags]

Examples:
  git diff main | phpelt coverage stitch --baseline main.json --partial build/coverage.json --diff - -o branch.json

Flags:
      --baseline report   the report of a run of every test
      --diff diff         a unified diff up to the files as they are now, or - for standard input
  -d, --dir directory     the directory of the project (default: the closest one above with a composer.json)
      --gone class        a test class that is no longer there or has other tests, which may be given again
  -h, --help              help for stitch
      --ignore path       a path whose changes reach no test, as docs or README.md, which may be given again
  -o, --output file       write to this file (default: standard output)
      --partial report    the report of the tests that ran again
      --php version       the version of PHP that the code is for (default: that of the project)
      --root directory    the directory that paths of changed files are relative to (default: the current one)
      --strip paths       how many directories to take off the paths of the diff, as patch -p does (default 1)
```

## phpelt fix

```text
Fix the issues that analyze reports and that have one safe fix, in the whole
project or in some of its files and directories.

With --simplify also write code simpler that is right as it is, where that does
not change what it does. These are suggestions: analyze does not report them.
Their rules are arrow-function, boolean-comparison, condition-as-value, else-after-exit, guard-clause, held-value, loop-to-function, negated-comparison, nested-if, null-coalescing, nullsafe, returned-variable, shared-code, short-ternary, switch-to-match.

Usage:
  phpelt fix [path]... [flags]

Examples:
  phpelt fix
  phpelt fix src --rule useless-cast --rule unused-label
  phpelt fix --check
  phpelt fix --simplify
  phpelt fix --simplify --check --format text

Flags:
      --check           tell which files have fixes and change none
  -d, --dir directory   the directory of the project (default: the closest one above with a composer.json)
  -f, --format string   how to report: files, text, json (default "files")
  -h, --help            help for fix
  -l, --level level     the PHPStan level, 0 to 10 or max (default: that of the project)
      --no-config       leave phpstan.neon and psalm.xml unread
      --php version     the version of PHP that the code is for (default: that of the project)
      --proof           add the rules that ask for a proof that nothing fails
      --psalm           add the rules that only Psalm has
  -r, --rule rule       fix the issues of this rule only, or simplify by it only; can be repeated
      --simplify        write code simpler as well that is right as it is
      --strict          add the rules of phpstan-strict-rules
```

## phpelt format

```text
Format the code of a project, or some of its files and directories, as the tool
does that it has a configuration for: pint.json or mago.toml. A project without
one is formatted as Pint does, by PER unless it requires Pint.

With - as the path the code comes from standard input and goes to standard output.

Usage:
  phpelt format [path]... [flags]

Examples:
  phpelt format
  phpelt format --check src
  phpelt format - --as src/Cart.php < src/Cart.php

Flags:
      --as path         the path that code from standard input is of
      --check           tell which files are not formatted and change none
  -d, --dir directory   the directory of the project (default: the closest one above with a composer.json)
  -h, --help            help for format
      --php version     the version of PHP that the code is for (default: that of the project)
      --tool string     format as this tool: pint, mago (default: that of the project)
```

## phpelt graph

```text
Draw a change for its review: the members that it is of, what leads to them on both sides,
and which uses it adds, takes away or leads somewhere else. What deserves a look comes
first: uses of what declares something else now, uses that lead elsewhere though nobody
changed them, routes to what is gone, and what no test ran.

The change is what git has as different between the files on disk and the last commit,
or the commit where they went apart from --base. New files are part of it unless git
ignores them. With --head it is that of another commit, which is not checked out. With
--diff it is a unified diff that leads to the files on disk.

Usage:
  phpelt graph [flags]

Examples:
  phpelt graph --base main
  phpelt graph --base main --report build/coverage.json --format json
  phpelt graph --base origin/main --head HEAD --link-template 'https://example.com/blob/{commit}/{path}#L{first}-L{last}'

Flags:
      --base revision       take what changed since this revision of git
      --depth number        how many uses to follow one after the other, or 0 for any number (default 2)
      --diff diff           a unified diff up to the files as they are now, or - for standard input
  -d, --dir directory       the directory of the project (default: the closest one above with a composer.json)
  -f, --format string       how to report: markdown, json (default "markdown")
      --head revision       take this revision of git in place of the files on disk
  -h, --help                help for graph
      --link-template URL   with --head, link members to this URL, in which {commit}, {path}, {first} and {last} are filled in
      --php version         the version of PHP that the code is for (default: that of the project)
      --report report       the report of a run of the tests before the change, to tell what they ran of it
      --root directory      the directory that paths of changed files are relative to (default: the current one)
      --strip paths         how many directories to take off the paths of the diff, as patch -p does (default 1)
```

## phpelt lsp

```text
Run the language server, on standard input and output unless a flag says otherwise.

Usage:
  phpelt lsp [flags]

Flags:
      --clientProcessId process   the process of the client, whose connection ends with it
  -h, --help                      help for lsp
      --pipe path                 connect to the client at this path of a Unix socket
      --socket port               connect to the client at this port of the machine
      --stdio                     talk over standard input and output, which is the default
```

## phpelt uses

```text
Find what uses members of a project: a Class::method, Class::$property,
Class::CONSTANT, class, function or constant by its full name, all code of a file, or
the code at file:line. Without one, find what uses the members that changed.

A use may be written, implied by PHP, or made by a framework, as a route that runs its
action. It is certain where the types show it, possible where one of several may run,
and by name where only the name is the same. What uses code by its name only is not
followed further. Uses of which it is not known what they are of are listed apart,
with the reason.

The change is what git has as different between the files on disk and the last commit,
or the commit where they went apart from --base. New files are part of it unless git
ignores them. With --head it is that of another commit, which is not checked out. With
--diff it is a unified diff that leads to the files on disk.

Usage:
  phpelt uses [member | file[:line]]... [flags]

Examples:
  phpelt uses 'App\Cart::total'
  phpelt uses src/Cart.php:42 --depth 0
  phpelt uses --base main --format markdown
  git diff -U0 | phpelt uses --diff -

Flags:
      --base revision    take what changed since this revision of git
      --depth number     how many uses to follow one after the other, or 0 for any number (default 1)
      --diff diff        a unified diff up to the files as they are now, or - for standard input
  -d, --dir directory    the directory of the project (default: the closest one above with a composer.json)
  -f, --format string    how to report: text, json, markdown, files (default "text")
      --head revision    take this revision of git in place of the files on disk
  -h, --help             help for uses
      --path file        list only uses in this file or directory, which may be given again
      --php version      the version of PHP that the code is for (default: that of the project)
      --root directory   the directory that paths of changed files are relative to (default: the current one)
      --strip paths      how many directories to take off the paths of the diff, as patch -p does (default 1)
```
