<?php

namespace PHPUnit\Framework;

abstract class TestCase
{
    protected function setUp(): void
    {
    }

    final public static function assertSame(mixed $expected, mixed $actual, string $message = ''): void
    {
    }

    final public static function assertEquals(mixed $expected, mixed $actual, string $message = ''): void
    {
    }

    final public static function assertTrue(mixed $condition, string $message = ''): void
    {
    }
}
