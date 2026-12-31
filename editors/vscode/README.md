# phpelt

PHP in VS Code, powered by [phpelt](https://github.com/stubbedev/phpelt), a
language server that never runs the project's code.

- What PHPStan and Psalm report, with the level, rules and baseline of the
  project's own configuration, and quick fixes.
- Completion, hover, signature help, definition, references, rename, call and
  type hierarchies, inlay hints, semantic highlighting and code lenses.
- Refactorings, sorted imports, and formatting in the style of Pint or mago.
- Blade templates, and what Laravel names in strings: routes, views,
  configuration and translation keys.

The server starts for the languages `php`, `blade` and `twig`. VS Code opens
`*.blade.php` files as PHP and colors them as such, which works as well: the
server knows templates by their name. An extension that adds a `blade` language
works too. This extension declares `twig` for `.twig` files, without a grammar.

## The server binary

The extension runs the `phpelt` binary it finds first:

1. the path in `phpelt.path`, which must be an absolute path to an executable;
2. `phpelt` on `PATH`;
3. the binary that ships inside the extension.

The extension is packaged separately for Linux (Alpine included) and Windows on
x64 and arm64 and macOS on arm64, each with its server inside. On other platforms
it comes without a server: `go install github.com/stubbedev/phpelt@latest`.

## Settings

The [server's settings](https://github.com/stubbedev/phpelt#settings) are in the
settings editor under `phpelt`, such as `phpelt.level` and
`phpelt.hints.variableTypes`. Only the values you set are sent to the server, so
the project decides the rest. The extension has three of its own:

| Setting | Default | Meaning |
| --- | --- | --- |
| `phpelt.path` | `""` | Absolute path of the `phpelt` binary; user settings only. A change restarts the server |
| `phpelt.coverage.marks` | `true` | Mark in the margin what the tests ran, by the last report of `phpelt coverage run` |
| `phpelt.trace.server` | `off` | Log the messages exchanged with the server to the phpelt output |

## Commands

- **phpelt: Restart Server** stops the server, looks for the binary again and
  starts it.
- **phpelt: Show Output** opens the server's log.
- **phpelt: Read All Projects Again** has the server forget what it read.
- **phpelt: Run the Tests That Changes Reach** runs the tests for what changed since
  the report, or since the last commit, and brings the report up to date.

The lenses above a declaration open its references or implementations. Those above
a test run it, and those above a function run the tests that cover it. That executes
workspace code, so they do nothing in Restricted Mode.
