<?php

namespace Shop\Tests;

use PHPUnit\Framework\Attributes\DataProvider;

final class CartTest extends ShopTestCase
{
    public function testStartsEmpty(): void
    {
        self::assertTrue($this->cart->isEmpty());
    }

    #[DataProvider('prices')]
    public function testAddsVat(float $price, int $total): void
    {
        $this->cart->add($price);
        self::assertSame($total, $this->cart->total());
    }

    public static function prices(): array
    {
        return ['one' => [1.0, 125], 'two' => [2.0, 250]];
    }
}
