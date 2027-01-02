# Check every change

```sh
phpelt coverage check                       # in the hook of an editor or an agent
phpelt coverage check --base origin/main
phpelt coverage check -- vendor/bin/pest --parallel
```

This finds what changed since the last check, runs the tests that it can reach, lays them
over the last report and gates the change. Where nothing changed, the last answer is given
again and no PHP starts.

- **The change that is gated** is that since `--base`, or else since the branch began: where it
  went apart from its upstream, or from the default branch where the upstream is its own.
- **Every test runs** at the first check and with `--all`, when the PHP, the command, a
  `--define` or the installed packages are others, and when a change does more than
  `coverage stitch` can lay over the report. The check says why.
- **When a test fails** the exit code is 1, and the next check looks at the same change again.
- **Without the extension** the same tests run, the change is listed with what uses it, and
  the exit code is 3.
- **A command** after `--` runs where every test has to. For some of them the runners of the
  project run with the PHP, its options and the `phpunit.xml` of that command, and with
  nothing else of it.
- **What git ignores** runs every test when it changes, where it sets up the project: `.env`,
  `phpunit.xml`, the INI files of PHP and what else the project is read from. Of other ignored
  files, databases and services the check does not know: use `--all` after those change.

What the tests write goes to standard error, and the answer in `--format` to standard output. The
last report is in the cache directory of the user, or in `--state`. A second check of the
project waits for the first, and one that is killed leaves the last state as it was.
