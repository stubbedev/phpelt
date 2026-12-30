# Building and publishing the VS Code extension

The extension lives in `editors/vscode`. It is TypeScript bundled by esbuild
into one file, so the `.vsix` carries no `node_modules`.

## Building and testing

From `editors/vscode`, inside `nix develop` (which provides Node.js):

| Command | What it does |
| --- | --- |
| `npm ci` | Installs the locked dependencies |
| `npm run lint` | ESLint with the strict type-checked rules |
| `npm run typecheck` | `tsc --noEmit` over the sources, tests and build script |
| `npm test` | Unit tests |
| `npm run test:integration` | Builds `phpelt`, downloads VS Code, and drives it with the extension |
| `npm run package -- <dist>` | Builds one `phpelt-<platform>-<version>.vsix` per platform from the binaries `just dist` wrote, and `phpelt-<version>.vsix` without a server for every other platform |

`package` takes the version from `package.json`, which is that of the binaries:

```sh
just dist v1.2.3
cd editors/vscode
npm version --no-git-tag-version 1.2.3
npm run package -- ../../dist
```

The integration test needs a display; on a headless Linux machine run it as
`xvfb-run -a npm run test:integration`, as CI does. The VS Code it downloads does
not start on NixOS; there, point the test at one from nixpkgs:

```sh
export PHPELT_VSCODE_EXECUTABLE="$(nix build --no-link --print-out-paths nixpkgs#vscodium)/lib/vscode/codium"
nix shell nixpkgs#xvfb-run -c xvfb-run -a npm run test:integration
```

`server/editors_test.go` compares the settings in `package.json` with those of
the server, so `go test ./server` fails when one of them changes alone.

## Releases

Pushing a `v*` tag runs `.github/workflows/release.yml`, which needs release
notes in `docs/releases/<tag>.md`. After the server binaries are released, the
`vscode` job sets the extension version to the tag, checks the binaries against
`SHA256SUMS`, packages the extension and attaches the `.vsix` files to the
release.

It then publishes to the Visual Studio Marketplace if the repository secret
`VSCE_PAT` is set, and to Open VSX if `OVSX_PAT` is set. A missing secret skips
that registry with a notice. Pre-release tags such as `v1.0.0-rc.1` are not
published to either.

## One-time setup

- **Visual Studio Marketplace**: an Azure DevOps personal access token of the
  publisher `stubbedev`, for all accessible organizations with the scope
  Marketplace: Manage. Check it with
  `VSCE_PAT=<token> npx vsce verify-pat stubbedev`.
- **Open VSX**: an access token from <https://open-vsx.org> for the namespace
  `stubbedev`. Check it with `OVSX_PAT=<token> npx ovsx verify-pat stubbedev`.
- Add both under Settings, Secrets and variables, Actions, as `VSCE_PAT` and
  `OVSX_PAT`.
