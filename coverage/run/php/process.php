<?php

declare(strict_types=1);

namespace Phpelt\Coverage;

/**
 * What this process ran, and in which of its tests. It writes that as one part of the report when it ends.
 *
 * What a test starts is told by the environment which test that is, and the name of a part begins with the
 * step of the process that started it. That way what belongs to a test that does not count is found again.
 */
final class Process
{
    private string $name;

    private int $pid;

    private int $step = 0;

    private readonly ?string $startedBy;

    private ?string $test = null;

    private bool $prepared = false;

    private bool $counts = true;

    /** @var list<string> */
    private array $dropped = [];

    private ?string $problem = null;

    /** Whether a test is known to run here that did not begin yet. */
    private bool $expected = false;

    private bool $written = false;

    public function __construct()
    {
        $this->pid = getmypid();
        $this->startedBy = self::environment('test');
        $this->name = self::below(self::environment('step'));
        // Others may end the process in their shutdown function, so there is the destructor as well.
        register_shutdown_function(fn() => register_shutdown_function($this->write(...)));
        $this->attempt('starting to measure', function (): void {
            \opcov\ensure_can_collect();
            if ($this->startedBy !== null) {
                \opcov\start();
            }
        });
        $this->tellChildren($this->startedBy);
    }

    public function __destruct()
    {
        $this->write();
    }

    public function belongsToATest(): bool
    {
        return $this->startedBy !== null;
    }

    /** What ran since the last test or bucket was for something other than a test. */
    public function outside(string $bucket, ?string $class = null): void
    {
        if ($this->test === null) {
            $this->attempt('measuring what ran outside of the tests', static fn() => \opcov\attribute_outside($bucket, $class));
        }
    }

    public function expectTest(): void
    {
        $this->expected = true;
    }

    public function begin(string $test): void
    {
        $this->expected = false;
        $test = self::text($test);
        if ($this->test !== null) {
            $this->problem ??= sprintf('the test %s began before %s had ended', $test, $this->test);

            return;
        }
        $this->test = $test;
        $this->prepared = false;
        $this->counts = true;
        $this->step++;
        $this->tellChildren($test);
        $this->attempt('starting to measure ' . $test, \opcov\start(...));
    }

    public function prepared(string $test): void
    {
        $this->prepared = $this->prepared || $this->runs($test);
    }

    /** A test that is skipped, incomplete or risky does not count as one that ran the code. */
    public function drop(string $test): void
    {
        $this->counts = $this->counts && !$this->runs($test);
    }

    /** Nothing tells the end of a test that did not come to its body. */
    public function endUnprepared(string $test): void
    {
        if (!$this->prepared) {
            $this->end($test);
        }
    }

    public function end(string $test): void
    {
        if ($this->runs($test)) {
            $this->finish();
            $this->step++;
            $this->tellChildren(null);
        }
    }

    public function problem(string $what): void
    {
        $this->problem ??= $what;
    }

    private function runs(string $test): bool
    {
        return $this->test !== null && $this->test === self::text($test);
    }

    private function finish(): void
    {
        $test = $this->counts ? $this->test : null;
        if (!$this->counts) {
            $this->dropped[] = $this->position();
        }
        $this->test = null;
        $this->attempt('measuring ' . $test, static fn() => \opcov\finish($test));
    }

    private function write(): void
    {
        if ($this->written) {
            return;
        }
        $this->written = true;
        if (getmypid() !== $this->pid) {
            $this->name = self::below($this->position());
            $this->dropped = [];
        }
        // What outlives the tests finds the directory gone.
        if (!is_dir(setting('parts'))) {
            return;
        }
        if ($this->test !== null) {
            $this->finish();
        }
        $part = setting('parts') . '/' . $this->name;
        $status = [];
        $this->attempt('writing what ran', function () use ($part, &$status): void {
            $status = \opcov\get_status();
            if ($status['collecting']) {
                \opcov\finish($this->startedBy);
            }
            if ($status['counters']['files_selected'] > 0) {
                \opcov\write_report($part . setting('part'), setting('report'));
            }
        });
        $note = array_filter([
            'dropped' => $this->dropped,
            'problem' => $this->problem,
            'untold' => $this->expected,
            'failed' => array_map(static fn(array $file): string => $file['reason'], $status['failed_files'] ?? []),
        ]);
        if ($note !== [] || ($status['counters']['files_selected'] ?? 0) === 0) {
            file_put_contents($part . setting('note'), json_encode((object) $note, JSON_INVALID_UTF8_SUBSTITUTE));
        }
    }

    private function attempt(string $what, callable $do): void
    {
        try {
            $do();
        } catch (\Throwable $e) {
            $this->problem ??= $what . ': ' . $e->getMessage();
        }
    }

    private function tellChildren(?string $test): void
    {
        putenv(setting('environment')['test'] . '=' . $test);
        putenv(setting('environment')['step'] . '=' . $this->position());
    }

    private function position(): string
    {
        return $this->name . '.' . $this->step;
    }

    private static function below(?string $step): string
    {
        return ($step === null ? '' : $step . '-') . bin2hex(random_bytes(6));
    }

    private static function environment(string $name): ?string
    {
        $value = getenv(setting('environment')[$name]);

        return $value === false || $value === '' ? null : $value;
    }

    /** The environment holds no zero bytes, and a report only UTF-8. */
    private static function text(string $test): string
    {
        $unfit = preg_match('//u', $test) === 1 ? '/\0/' : '/[\0\x80-\xff]/';

        return preg_replace_callback($unfit, static fn(array $byte): string => sprintf('\x%02x', ord($byte[0])), $test);
    }
}
