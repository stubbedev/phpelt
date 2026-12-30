<?php

declare(strict_types=1);

namespace Fixture\Tests;

use Fixture\Kind;
use Fixture\Schema;
use PHPUnit\Framework\TestCase;

final class SchemaTest extends TestCase
{
    public function testARangeHasTwoArguments(): void
    {
        self::assertSame(['from', 'to'], array_map(static fn($arg): string => $arg->name, Schema::argsOf(Kind::Range)));
    }
}
