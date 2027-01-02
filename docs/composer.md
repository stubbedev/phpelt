# Install with Composer

This works from the first release on.

The package has no binary, but `vendor/bin/phpelt`, which downloads that of its version when it first runs. It checks it
against the checksums of the release and keeps it in the cache directory of the user, for all projects. So
`composer.lock` decides which phpelt runs. It needs PHP 7.4 and Composer 2.2, and no extension but those of Composer.

```sh
composer require --dev stubbedev/phpelt
vendor/bin/phpelt analyze
```

- **Ahead, as in the build of an image:** any run downloads the binary. `PHPELT_BINARY_DIR` names another directory for
  it, which the user that runs phpelt later can read:

  ```dockerfile
  ENV PHPELT_BINARY_DIR=/opt/phpelt
  RUN vendor/bin/phpelt --version
  ```

- **Without the network:** `PHPELT_BINARY` is the path of a binary that is there already, which is run as it is.
  `PHPELT_RELEASES` is the URL of a mirror, which has the files of a release below `v1.2.3/`, `SHA256SUMS` too.
- **Through a proxy:** `https_proxy` and `no_proxy` are obeyed.
- **From a branch** it is refused, as only releases have binaries. `PHPELT_BINARY` can name one that you built.
- **Signals:** with the PHP extension pcntl, the script becomes phpelt. Without it, as on Windows and in the
  `php` images of Docker, phpelt is a process below that of PHP. Ctrl+C reaches both, but on Linux and macOS a signal
  that is sent to PHP alone ends only PHP.

Binaries of older versions stay in the directory, `phpelt/bin` in the cache directory, and may be deleted.
