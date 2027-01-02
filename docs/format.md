# Format

```sh
phpelt format                 # the whole project
phpelt format src             # some of it
phpelt format --check         # list what is not formatted, and change nothing
phpelt format --tool pint     # as Pint, whatever the project has
```

```text
src/Item.php
src/Receipt.php
2 of 3 files not formatted
```

The style is that of the tool that the project has a configuration for, `pint.json` or `mago.toml`. Without one it is
Laravel's where the project requires Pint, and PER elsewhere. The tools themselves need not be installed.

With `-` the code comes from standard input and goes to standard output, as editors want it. `--as` is the path it is of:

```sh
phpelt format - --as src/Cart.php < src/Cart.php
```
