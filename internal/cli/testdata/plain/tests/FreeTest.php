<?php

namespace Shop\Tests;

use PHPUnit\Framework\TestCase;
use Shop\Free;

final class FreeTest extends TestCase
{
    public function testIsNothing(): void
    {
        self::assertSame(0, (new Free())->of(100));
    }
}
