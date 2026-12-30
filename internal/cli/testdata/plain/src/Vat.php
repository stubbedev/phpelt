<?php

namespace Shop;

final class Vat implements Rate
{
    public const int PERCENT = 25;

    public function of(int $cents): int
    {
        return intdiv($cents * self::PERCENT, 100);
    }
}
