# Work on phpelt

- What says something about PHP belongs in phpkit. This repository has the
  protocol and the presentation.
- `nix develop` has the tools. `just check` runs all checks, and
  `just generate` writes `protocol/` again from the meta model of the
  specification, and `just reference` the [commands](commands.md) from their help.
- `just smoke` tries the server in headless Neovim, and `just dist` builds the
  release binaries. Building and publishing the extensions is described for
  [VS Code](vscode-publishing.md) and [Zed](zed-publishing.md), and that of
  [the Composer package](composer-publishing.md) likewise.
- `PHPELT_PLAY=/path/to/project go test -run TypingInAProject ./server` types the
  files of a project into the server.
- `just site` shows this site, which `pages.yml` builds and publishes from `main`.
