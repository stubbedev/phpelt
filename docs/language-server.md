# Language server

```sh
phpelt lsp                 # standard input and output
phpelt lsp --socket 9000
phpelt lsp --pipe /tmp/phpelt.sock
```

It has every message of the Language Server Protocol 3.18. [Editors](editors.md) has the set-up of each editor. Blade
templates work like PHP files, as the language `blade` or by their name. They are not formatted by Pint, and have no
fixes.

## Settings

The client gives them as the section `phpelt`, or as `initializationOptions`.

| Setting | Default | |
|---|---|---|
| `phpVersion` | that of the project | the PHP that the code is for, as `"8.4"` |
| `level` | that of the project | PHPStan level, 0 to 10 |
| `strict`, `psalm` | as the project has it | the rules of phpstan-strict-rules, and those only Psalm has |
| `proof` | `false` | rules that ask for a proof that nothing fails |
| `inferUndeclared` | `true` | read types that are not declared from the code |
| `ownSettings` | `false` | leave `phpstan.neon` and `psalm.xml` unread |
| `formatter` | `auto` | what the project uses, `pint`, `mago` or `none` |
| `onSave.format` | `false` | format before a file is saved |
| `hints.parameterNames`, `hints.parameterTypes`, `hints.returnTypes` | `true` | what is shown within a line |
| `onSave.organizeImports` | `false` | sort imports before a file is saved |
| `hints.variableTypes` | `false` | the types of variables as well |
| `coverage.report` | `"coverage.json"` | the report to show, below the project, or empty for none |
| `coverage.diagnostics` | `true` | hints on what no test reached |
| `simplify.diagnostics` | `false` | hints on code that could be simpler, whose quick fix writes it so |
| `telemetry` | `false` | tell the client how long opening a project took |

## Simpler code

What `phpelt fix --simplify` does is offered as a refactoring at the cursor and in the selection, and for the whole file
as the source action `source.simplify`, which an editor may also run when it saves. With `simplify.diagnostics` such
code has a hint too.

## Coverage

The server shows the last report of `phpelt coverage run`, reads it again when it
changes, and costs nothing where there is none:

- lines that no test ran, and outcomes that none had, as hints;
- on hover, how many tests ran the line, and which when they are few;
- above a function, how many tests cover it, which runs them;
- in the margin, what ran, where the editor can draw it.

What is known moves along with the lines while you type. A function with changed
lines is said to have changed since the report. A file that was already another when
the server first saw it has nothing shown but that the report is of another version.

`phpelt.runImpacted` runs the tests that what changed since the report can reach, as
it is saved. With the extension opcov it brings the report up to date; where only a
run of every test could do that, it says so and leaves the report as it was.
A message also names the files of which more tests ran than were asked for, as their
runner cannot run one alone, and those with tests that no suite has, which did not run.

## Commands

| Command | |
|---|---|
| `phpelt.reopen` | read all projects again |
| `phpelt.runTest` | run a test with PHPUnit, Pest, Behat, Codeception or PHPSpec, when its lens is chosen |
| `phpelt.runCovering` | run the tests that cover a function, when its lens is chosen |
| `phpelt.runImpacted` | run the tests that what changed since the report or the last commit can reach |
| `phpelt.showLocations` | show the places of a lens |
| `phpelt.uses` | give what `phpelt uses` finds, of `names`, of the member at a `position`, or of what changed |
| `phpelt.graph` | give what `phpelt graph` draws |
| `phpelt.impact` | give what `phpelt coverage impact` selects, with its `filter` |

The last three answer as the commands do with `--format json`, from what the server has read and with
what is not saved yet. They take one object: the `uri` of a file of the project, and if need be
the `depth`, `0` for any, the revision `base` that the change begins at, the path of a `report`, and paths that
are `ignored`.
