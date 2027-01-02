<?php

declare(strict_types=1);

namespace Phpelt\Coverage;

use PHPUnit\Event\CollectingDispatcher;
use PHPUnit\Event\Facade;

/** PHPUnit and what runs on it: Pest, paratest and the workers of both. */
final class PHPUnit implements Runner
{
    public function sign(): string
    {
        return 'PHPUnit\Event\Facade';
    }

    public function replaced(): array
    {
        return ['OpCov\PHPUnit\Extension' => __DIR__ . '/extension.php'];
    }

    public function listen(Process $process): bool
    {
        try {
            return \function_exists('__phpunit_run_isolated_test') ? $this->listenInIsolation($process) : $this->listenToAll($process);
        } catch (\Throwable $e) {
            $process->problem('listening to PHPUnit, of which 12 and 13 are known: ' . $e->getMessage());

            return true;
        }
    }

    private function listenToAll(Process $process): bool
    {
        require_once __DIR__ . '/subscribers.php';
        $facade = Facade::instance();
        $facade->registerSubscribers(...subscribers($process));
        // The attempts of a test that is tried again are told as they happen only to these.
        if (method_exists($facade, 'registerSubscribersForCollectedEvents')) {
            $facade->registerSubscribersForCollectedEvents(...subscribers($process));
        }

        return true;
    }

    /**
     * A test that has a process to itself sends its events to the first process when it is over. They are to be
     * had here once the dispatcher that collects them is there, which PHPUnit 13 gives only to its extensions.
     * The archive of PHPUnit asks for no more classes by then, so that its tests stay untold.
     */
    private function listenInIsolation(Process $process): bool
    {
        $emitter = Facade::emitter();
        $dispatcher = self::inner($emitter, 'dispatcher');
        if (!$dispatcher instanceof CollectingDispatcher) {
            $process->expectTest();

            return false;
        }
        require_once __DIR__ . '/subscribers.php';
        $process->outside('bootstrap');
        $direct = self::inner($dispatcher, 'isolatedDirectDispatcher');
        foreach (subscribers($process) as $subscriber) {
            $direct->registerSubscriber($subscriber);
        }

        return true;
    }

    private static function inner(object $of, string $property): mixed
    {
        return (new \ReflectionProperty($of, $property))->getValue($of);
    }
}
