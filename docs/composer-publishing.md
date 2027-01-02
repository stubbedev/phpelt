# Publishing the Composer package

The package `stubbedev/phpelt` is this repository: `composer.json` is at its root, and the launcher in `composer/`.
`.gitattributes` leaves tests, documentation and the editor extensions out of the archive that Composer downloads. GitHub
makes its source archives by the same rules, and some build phpelt from those, as Nix does with `github:stubbedev/phpelt`:
what the build needs has to stay in.

## Once

1. Submit `https://github.com/stubbedev/phpelt` at <https://packagist.org/packages/submit>.
2. Let Packagist hear of new tags: sign in there with GitHub and grant it access, which sets up the webhook. The page of
   the package warns as long as it is not updated by itself.

## Each release

Nothing: Packagist reads the version from the tag. Before the release workflow publishes the binaries, it installs the
package as that version and runs the binary that it finds, so a tag that Composer does not read as a version or an
asset of another name stops the release.

The tag is there some minutes before the binaries. Until then `vendor/bin/phpelt` says that it cannot download them.
