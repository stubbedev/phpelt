<?php

namespace Shop\Tests;

use Shop\Printer;

final class PrinterTest extends ShopTestCase
{
    public function testReceipt(): void
    {
        self::assertSame('Total: 0', (new Printer())->receipt($this->cart));
    }
}
