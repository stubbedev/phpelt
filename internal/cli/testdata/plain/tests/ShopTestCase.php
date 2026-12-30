<?php

namespace Shop\Tests;

use PHPUnit\Framework\TestCase;
use Shop\Cart;
use Shop\Vat;

abstract class ShopTestCase extends TestCase
{
    protected Cart $cart;

    protected function setUp(): void
    {
        $this->cart = new Cart(new Vat());
    }
}
