# phpelt

A PHP language server that implements every message of the Language Server
Protocol 3.18. It reads PHP with [phpkit](https://github.com/stubbedev/phpkit)
and never runs the project's code to answer.

## Run

```sh
go install github.com/stubbedev/phpelt@latest
phpelt            # standard input and output
phpelt -socket 9000
phpelt -pipe /tmp/phpelt.sock
```

Neovim:

```lua
vim.lsp.config("phpelt", {
  cmd = { "phpelt" },
  filetypes = { "php" },
  root_markers = { "composer.json", ".git" },
})
vim.lsp.enable("phpelt")
```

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
| `formatter` | what the project uses | `pint`, `mago` or `none` |
| `onSave.format` | `false` | format before a file is saved |
| `hints.parameterNames`, `hints.parameterTypes`, `hints.returnTypes` | `true` | what is shown within a line |
| `onSave.organizeImports` | `false` | sort imports before a file is saved |
| `hints.variableTypes` | `false` | the types of variables as well |
| `telemetry` | `false` | tell the client how long opening a project took |

What the project says comes from `phpstan.neon` with its baselines, else from
`psalm.xml`, and the PHP version from there or from `composer.json`.

## Commands

| Command | |
|---|---|
| `phpelt.reopen` | read all projects again |
| `phpelt.runTest` | run a test with Pest or PHPUnit, when its lens is chosen |
| `phpelt.showLocations` | show the places of a lens |

## Work on it

- What says something about PHP belongs in phpkit. This repository has the
  protocol and the presentation.
- `nix develop` has the tools. `just check` runs all checks, and
  `just generate` writes `protocol/` again from the meta model of the
  specification.
- `PHPELT_PLAY=/path/to/project go test -run TypingInAProject ./server` types the
  files of a project into the server.
