#!/usr/bin/env bash
set -euo pipefail

phpelt="${1:?usage: kept-smoke.sh <phpelt binary>}"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/shop/src" "$work/cache"
export XDG_CACHE_HOME="$work/cache" LOCALAPPDATA="$work/cache"
if command -v cygpath > /dev/null; then
  LOCALAPPDATA="$(cygpath -w "$work/cache")"
fi
cd "$work/shop"

fail() {
  printf 'kept state smoke test failed: %s\n' "$1" >&2
  exit 1
}

analyzes() {
  local wanted="$1" mark="$2" code=0 said
  said="$("$phpelt" analyze 2>&1)" || code=$?
  [[ "$code" == "$wanted" && "$said" == *"$mark"* ]] || fail "exit $code, wanted $wanted with \"$mark\": $said"
}

cat > composer.json << 'JSON'
{"require": {"php": "^8.4"}, "autoload": {"psr-4": {"App\\": "src/"}}}
JSON
cat > src/Cart.php << 'PHP'
<?php

namespace App;

final class Cart
{
    public function total(): int
    {
        return 1;
    }
}
PHP
cat > src/Page.php << 'PHP'
<?php

namespace App;

final class Page
{
    public function show(Cart $cart): int
    {
        return $cart->total();
    }
}
PHP
# A file is kept only once it is older than the time in which two changes look the same.
sleep 1

analyzes 0 ""
[[ -n "$(find "$work/cache" -name '*.state')" ]] || fail "no state is kept"
analyzes 0 ""
sed 's/total/sum/' src/Cart.php > src/Changed.php
mv src/Changed.php src/Cart.php
analyzes 1 "src/Page.php"
sed 's/total/sum/' src/Page.php > src/Changed.php
mv src/Changed.php src/Page.php
analyzes 0 ""
