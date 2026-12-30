<?php

declare(strict_types=1);

namespace Composer\Autoload {
    /**
     * Composer calls this by its short name, so this one is called. Its loader wants to be the first that is
     * asked for a class, and so do we.
     */
    function spl_autoload_register(?callable $callback = null, bool $throw = true, bool $prepend = false): bool
    {
        $registered = \spl_autoload_register($callback, $throw, $prepend);
        \Phpelt\Coverage\Runners::lead();

        return $registered;
    }
}

namespace Phpelt\Coverage {
    /** A test runner that tells when its tests begin and end. */
    interface Runner
    {
        /** The class that is there when the runner is. */
        public function sign(): string;

        /** Listens to the tests, and tells whether that is all there is to do. It is asked again with the next class. */
        public function listen(Process $process): bool;
    }

    /**
     * The runners that may turn up in the process. The classes that are asked for tell of them, as nothing of a
     * project is loaded yet when this is.
     */
    final class Runners
    {
        /** @var array<string, \Closure(): bool> what listens to a runner, by its sign */
        private static array $awaited = [];

        private static bool $busy = false;

        public static function await(Process $process): void
        {
            require __DIR__ . '/phpunit.php';
            foreach ([new PHPUnit()] as $runner) {
                self::$awaited[$runner->sign()] = static fn(): bool => $runner->listen($process);
            }
            self::lead();
        }

        /** The loaders are not taken away again, as PHP may be going through them. */
        public static function lead(): void
        {
            if (self::$awaited !== []) {
                \spl_autoload_register(static fn(string $class) => self::asked($class), prepend: true);
            }
        }

        private static function asked(string $class): void
        {
            if (self::$busy || self::$awaited === []) {
                return;
            }
            self::$busy = true;
            if (isset(self::$awaited[$class])) {
                self::load($class);
            }
            foreach (self::$awaited as $sign => $listen) {
                if (class_exists($sign, false) && $listen()) {
                    unset(self::$awaited[$sign]);
                }
            }
            self::$busy = false;
        }

        /** PHP asks no loader for a class that one is asked for already. */
        private static function load(string $class): void
        {
            foreach (spl_autoload_functions() as $load) {
                $load($class);
                if (class_exists($class, false)) {
                    return;
                }
            }
        }
    }
}
