<?php

declare(strict_types=1);

namespace Fixture\Tests;

use Fixture\Label;
use Fixture\Shipping;
use PHPUnit\Framework\Attributes\DataProvider;
use PHPUnit\Framework\Attributes\RunInSeparateProcess;
use PHPUnit\Framework\TestCase;

final class ProcessTest extends TestCase
{
    #[RunInSeparateProcess]
    public function testAlone(): void
    {
        self::assertSame(490, Shipping::cost(1, 0));
    }

    #[RunInSeparateProcess]
    public function testAloneAndSkipped(): void
    {
        self::assertSame(1290, self::costInAnotherProcess());
        self::markTestSkipped('nor does its process count');
    }

    /**
     * @return iterable<string, array{string}>
     */
    public static function names(): iterable
    {
        yield "not UTF-8 \xff" => ['Ada'];
    }

    #[DataProvider('names')]
    public function testANameOfBytes(string $name): void
    {
        self::assertSame('ADA, Oslo', Label::format($name, 'Oslo'));
    }

    public function testStartsAnother(): void
    {
        self::assertSame(1290, self::costInAnotherProcess());
    }

    public function testStartsAnotherAndIsSkipped(): void
    {
        self::assertSame(1290, self::costInAnotherProcess());
        self::markTestSkipped('nor does its process count');
    }

    public function testRisky(): void
    {
        Label::path(['no assertion']);
    }

    private static function costInAnotherProcess(): int
    {
        return (int) exec(escapeshellarg(PHP_BINARY) . ' ' . escapeshellarg(dirname(__DIR__, 2) . '/src/child.php') . ' 9000');
    }
}
