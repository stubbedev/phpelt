<?php

declare(strict_types=1);

namespace Phpelt\Coverage;

use PHPUnit\Event\Event;
use PHPUnit\Event\Facade;
use PHPUnit\Event\Subscriber;
use PHPUnit\Event\Test;
use PHPUnit\Event\TestRunner;

abstract class Told
{
    public function __construct(private readonly \Closure $what) {}

    public function notify(Event $event): void
    {
        ($this->what)($event);
    }
}

/**
 * PHPUnit tells the events of a test again once it is over when the test had a process to itself, or was tried
 * more than once. They were heard as they happened.
 */
function toldAgain(): bool
{
    foreach (debug_backtrace(DEBUG_BACKTRACE_IGNORE_ARGS, 8) as $frame) {
        if ($frame['function'] === 'forward' && ($frame['class'] ?? '') === Facade::class) {
            return true;
        }
    }

    return false;
}

/** @return list<Subscriber> */
function subscribers(Process $process): array
{
    $begin = static function (Test\PreparationStarted $event) use ($process): void {
        if (!toldAgain()) {
            $process->begin($event->test()->id());
        }
    };
    $prepared = static fn(Test\Prepared $event) => $process->prepared($event->test()->id());
    $drop = static fn(Event $event) => $process->drop($event->test()->id());
    $skip = static function (Event $event) use ($process): void {
        $process->drop($event->test()->id());
        $process->endUnprepared($event->test()->id());
    };
    $fail = static fn(Event $event) => $process->endUnprepared($event->test()->id());
    $end = static fn(Test\Finished $event) => $process->end($event->test()->id());
    $bootstrap = static fn() => $process->outside('bootstrap');
    $provider = static fn(Test\DataProviderMethodFinished $event) => $process->outside('providers', $event->testMethod()->className());
    $class = static fn(Event $event) => $process->outside('class_setup', $event->testClassName());

    return [
        new class ($begin) extends Told implements Test\PreparationStartedSubscriber {},
        new class ($prepared) extends Told implements Test\PreparedSubscriber {},
        new class ($drop) extends Told implements Test\ConsideredRiskySubscriber {},
        new class ($skip) extends Told implements Test\SkippedSubscriber {},
        new class ($skip) extends Told implements Test\MarkedIncompleteSubscriber {},
        new class ($fail) extends Told implements Test\PreparationErroredSubscriber {},
        new class ($fail) extends Told implements Test\PreparationFailedSubscriber {},
        new class ($fail) extends Told implements Test\FailedSubscriber {},
        new class ($fail) extends Told implements Test\ErroredSubscriber {},
        new class ($end) extends Told implements Test\FinishedSubscriber {},
        new class ($bootstrap) extends Told implements TestRunner\EventFacadeSealedSubscriber {},
        new class ($provider) extends Told implements Test\DataProviderMethodFinishedSubscriber {},
        new class ($class) extends Told implements Test\BeforeFirstTestMethodFinishedSubscriber {},
        new class ($class) extends Told implements Test\AfterLastTestMethodFinishedSubscriber {},
    ];
}
