<?php

namespace Shop;

final class Printer
{
    public function receipt(Cart $cart): string
    {
        return 'Total: ' . $cart->total();
    }

    public function label(object $thing): string
    {
        return 'Label: ' . $thing->total();
    }

    public function call(object $thing, string $method): mixed
    {
        return $thing->$method();
    }
}
