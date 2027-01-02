<?php

declare(strict_types=1);

namespace Phpelt\Composer;

use Composer\InstalledVersions;
use ErrorException;
use RuntimeException;
use Throwable;

final class Launcher
{
    public const BINARY = 'PHPELT_BINARY';
    private const BINARY_DIRECTORY = 'PHPELT_BINARY_DIR';
    private const RELEASES = 'PHPELT_RELEASES';

    private const PACKAGE = 'stubbedev/phpelt';
    private const PUBLIC_RELEASES = 'https://github.com/stubbedev/phpelt/releases/download';
    private const ARCHITECTURES = ['x86_64' => 'amd64', 'aarch64' => 'arm64'];

    private const COULD_NOT_WORK = 2;
    private const ENDED_BY_SIGNAL = 128;
    private const LONGEST_WAIT_MICROSECONDS = 50000;

    /**
     * @param list<string> $arguments
     */
    public static function main(?string $autoload, array $arguments): int
    {
        ini_set('display_errors', 'stderr');
        set_error_handler(static function (int $level, string $message, string $file, int $line): bool {
            throw new ErrorException($message, 0, $level, $file, $line);
        }, E_WARNING | E_NOTICE);

        try {
            return self::run(self::binary($autoload), $arguments);
        } catch (Throwable $cause) {
            fwrite(STDERR, 'phpelt: ' . $cause->getMessage() . PHP_EOL);

            return self::COULD_NOT_WORK;
        }
    }

    private static function binary(?string $autoload): string
    {
        $given = self::environment(self::BINARY);
        if ($given !== null) {
            return $given;
        }
        if ($autoload === null) {
            throw new RuntimeException('this is started by the script that Composer makes of it, vendor/bin/phpelt');
        }

        $tag = self::tag(dirname($autoload));
        $suffix = PHP_OS_FAMILY === 'Windows' ? '.exe' : '';
        $asset = 'phpelt-' . $tag . '-' . self::platform() . $suffix;
        $directory = self::environment(self::BINARY_DIRECTORY) ?? self::cache() . '/phpelt/bin';
        $binary = $directory . '/' . $asset;
        if (!is_file($binary)) {
            require __DIR__ . '/Release.php';
            require __DIR__ . '/Download.php';
            $releases = self::environment(self::RELEASES) ?? self::PUBLIC_RELEASES;
            (new Release(rtrim($releases, '/') . '/' . $tag, $tag))->place($asset, $directory);
        }

        return $binary;
    }

    private static function tag(string $vendor): string
    {
        require_once $vendor . '/composer/InstalledVersions.php';
        $version = (string) InstalledVersions::getPrettyVersion(self::PACKAGE);
        if (preg_match('/^v?(\d+\.\d+\.\d+(?:-(?!dev$)[0-9A-Za-z.-]+)?)$/D', $version, $parts) === 1) {
            return 'v' . $parts[1];
        }

        throw new RuntimeException(sprintf(
            '%s is installed as %s, and only releases have a binary. Require a release, or build this version with '
            . '`go install github.com/stubbedev/phpelt@%s` and name the binary in %s',
            self::PACKAGE,
            $version,
            InstalledVersions::getReference(self::PACKAGE) ?? 'main',
            self::BINARY,
        ));
    }

    private static function platform(): string
    {
        $machine = strtolower(php_uname('m'));

        return strtolower(PHP_OS_FAMILY) . '-' . (self::ARCHITECTURES[$machine] ?? $machine);
    }

    private static function cache(): string
    {
        switch (PHP_OS_FAMILY) {
            case 'Windows':
                $places = ['LOCALAPPDATA' => ''];
                break;
            case 'Darwin':
                $places = ['HOME' => '/Library/Caches'];
                break;
            default:
                $places = ['XDG_CACHE_HOME' => '', 'HOME' => '/.cache'];
        }
        foreach ($places as $variable => $below) {
            $directory = self::environment($variable);
            if ($directory !== null) {
                return $directory . $below;
            }
        }

        throw new RuntimeException(sprintf(
            'there is no directory to keep the binary in: set %s, or %s to a directory for it',
            implode(' or ', array_keys($places)),
            self::BINARY_DIRECTORY,
        ));
    }

    public static function environment(string $variable): ?string
    {
        $value = getenv($variable);

        return $value === false || $value === '' ? null : $value;
    }

    /**
     * @param list<string> $arguments
     */
    private static function run(string $binary, array $arguments): int
    {
        if (!is_executable($binary)) {
            throw new RuntimeException(sprintf('cannot start %s: there is no program that may be run', $binary));
        }
        try {
            if (function_exists('pcntl_exec')) {
                pcntl_exec($binary, $arguments);
            }

            return self::await($binary, $arguments);
        } catch (ErrorException $cause) {
            throw new RuntimeException(sprintf('cannot start %s: %s', $binary, $cause->getMessage()), 0, $cause);
        }
    }

    /**
     * @param list<string> $arguments
     */
    private static function await(string $binary, array $arguments): int
    {
        $windows = PHP_OS_FAMILY === 'Windows';
        if ($windows) {
            sapi_windows_set_ctrl_handler(static function (int $event): void {});
        }
        $pipes = [];
        $process = proc_open(array_merge([$binary], $arguments), [STDIN, STDOUT, STDERR], $pipes);
        if ($process === false) {
            throw new RuntimeException(sprintf('cannot start %s', $binary));
        }
        if ($windows) {
            return proc_close($process);
        }
        $wait = 1000;
        while (($state = proc_get_status($process))['running']) {
            usleep($wait);
            $wait = min(2 * $wait, self::LONGEST_WAIT_MICROSECONDS);
        }

        return $state['signaled'] ? self::ENDED_BY_SIGNAL + $state['termsig'] : $state['exitcode'];
    }
}
