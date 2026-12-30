<?php

namespace Shop;

function cents(float $amount): int
{
    return (int) round($amount * 100);
}
