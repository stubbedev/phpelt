# Editor setup

`phpelt lsp` speaks LSP over stdio. Put the binary on `PATH`
(`go install github.com/stubbedev/phpelt@latest`, or a release binary) and point
your editor at `phpelt lsp`; the VS Code extension carries the binary, and the
Zed extension can download it. In a project that has phpelt from Composer, the
command is `vendor/bin/phpelt lsp`. The [server's page](language-server.md#settings) lists the
settings.

The server answers for PHP, Blade and Twig. A Twig template is read when it is in
a directory that the project gives to Twig.

## Neovim

Neovim 0.11 and later knows the filetypes `php`, `blade` and `twig` by itself:

```lua
local coverage = vim.api.nvim_create_namespace("phpelt.coverage")
local signs = { ran = "DiagnosticSignOk", partly = "DiagnosticSignWarn", unrun = "DiagnosticSignError", impossible = "NonText" }

vim.lsp.config("phpelt", {
  cmd = { "phpelt", "lsp" },
  filetypes = { "php", "blade", "twig" },
  root_markers = { "composer.json", ".git" },
  settings = { phpelt = vim.empty_dict() },
  capabilities = { experimental = { phpeltCoverage = true } },
  handlers = {
    ["phpelt/coverage"] = function(_, result)
      local buffer = vim.uri_to_bufnr(result.uri)
      vim.api.nvim_buf_clear_namespace(buffer, coverage, 0, -1)
      for _, lines in ipairs(result.lines) do
        for line = lines.first, lines.last do
          vim.api.nvim_buf_set_extmark(buffer, coverage, line, 0, { sign_text = "▎", sign_hl_group = signs[lines.state], strict = false })
        end
      end
    end,
  },
  commands = {
    ["phpelt.showLocations"] = function(command, ctx)
      local client = assert(vim.lsp.get_client_by_id(ctx.client_id))
      local locations = command.arguments[1].locations
      local items = vim.lsp.util.locations_to_items(locations, client.offset_encoding)
      vim.fn.setqflist({}, " ", { title = command.title, items = items })
      vim.cmd.copen()
    end,
  },
})
vim.lsp.enable("phpelt")
```

`settings.phpelt` takes the server's settings, as in
`settings = { phpelt = { level = 8, hints = { variableTypes = true } } }`.

`phpelt.showLocations` is what a lens with references or implementations runs;
the function above puts them in the quickfix list. The commands without an argument
run so, here for the tests that what changed can reach:

```lua
vim.lsp.get_clients({ name = "phpelt" })[1]:exec_cmd({ title = "Tests", command = "phpelt.runImpacted" })
```

The signs show what the tests ran, by the last
[report](language-server.md#coverage). Leave out `capabilities` and
`handlers` for none.

`just smoke` runs `scripts/nvim-smoke.lua`, which loads the configuration above
into headless Neovim and tries it.

## VS Code

Install the phpelt extension, `stubbedev.phpelt`:

- from the Visual Studio Marketplace or, in VSCodium, from
  [Open VSX](https://open-vsx.org), once it is published there;
- from a release: download `phpelt-<platform>-<version>.vsix` from the
  [release page](https://github.com/stubbedev/phpelt/releases) and run
  `code --install-extension phpelt-<platform>-<version>.vsix`.

It runs the binary named by `phpelt.path` (an absolute path, set in user
settings), else `phpelt` on `PATH`, else the one inside the extension. The
server's settings are VS Code settings under `phpelt`; only those you set are
sent, so the project decides the rest. More in the extension's
[README](https://github.com/stubbedev/phpelt/tree/main/editors/vscode#readme).

## Zed

Install the extension from the command palette with `zed: extensions` once it is
published, or with `zed: install dev extension` from `editors/zed`. It needs Zed
0.205 or later.

It registers phpelt for the languages that Zed knows as PHP, Blade and Twig,
which come from the extensions PHP, Laravel Blade and Twig: install those for the
files to get a language at all.

It runs the binary named by `lsp.phpelt.binary.path`, else `phpelt` on `PATH`,
else the binary for your platform from the latest release, which it downloads
once and verifies against the release's `SHA256SUMS`. The server's settings go
under `lsp.phpelt.settings`:

```json
{
  "lsp": {
    "phpelt": {
      "binary": { "path": "/usr/local/bin/phpelt" },
      "settings": { "level": 8, "hints": { "variableTypes": true } }
    }
  }
}
```

Zed starts every language server registered for a language, so turn off those
that answer the same files twice:

```json
{
  "languages": {
    "PHP": { "language_servers": ["phpelt", "!phpactor", "!intelephense", "!phptools", "..."] }
  }
}
```

Coverage is shown as hints, hovers and lenses; Zed gives an extension no way to
draw in the margin, or to handle a command of the server, so a lens with several
references writes them to the server's log.

## Any other client

Start `phpelt lsp` for the language ids `php` and `blade` (or `php` for
`*.blade.php` files, which the server knows by their name), with the directory of
`composer.json` as the workspace folder. Give the settings as the section `phpelt`
of `workspace/configuration`, or as `initializationOptions`.

| Command | Argument | What a client does with it |
|---|---|---|
| `phpelt.showLocations` | `{uri, position, locations}` | show the locations itself, or let the server open the only one and log several |
| `phpelt.runTest` | `{path, class, name}` | send it to the server, which runs the test, or all of the class or file where the rest is left out |
| `phpelt.runCovering` | `{uri, name}` | send it to the server, which runs the tests that ran a function |
| `phpelt.runImpacted` | none, or `{uri, base, ignored}` | send it to the server, which runs the tests that what changed can reach |
| `phpelt.reopen` | none | send it to the server |

A client with `experimental: {phpeltCoverage: true}` among its capabilities is sent
`phpelt/coverage` for each open document: `{uri, version, lines: [{first, last, state}]}`,
with lines from 0, the last among them, and a state of `ran`, `partly`, `unrun` or
`impossible`. Each replaces the one before.
