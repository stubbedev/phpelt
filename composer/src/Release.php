<?php

declare(strict_types=1);

namespace Phpelt\Composer;

use ErrorException;
use RuntimeException;

final class Release
{
    private const CHECKSUMS = 'SHA256SUMS';

    private string $url;
    private string $tag;

    public function __construct(string $url, string $tag)
    {
        $this->url = $url;
        $this->tag = $tag;
    }

    public function place(string $asset, string $directory): void
    {
        self::make($directory);
        $lock = fopen($directory . '/.lock', 'c');
        if ($lock === false || !flock($lock, LOCK_EX)) {
            throw new RuntimeException(sprintf('cannot lock %s/.lock', $directory));
        }
        try {
            clearstatcache();
            if (!is_file($directory . '/' . $asset)) {
                $this->download($asset, $directory);
            }
        } finally {
            fclose($lock);
        }
    }

    private function download(string $asset, string $directory): void
    {
        $part = $directory . '/.' . $asset . '.' . bin2hex(random_bytes(8));
        try {
            $expected = $this->checksum($asset, $part);
            fwrite(STDERR, sprintf('phpelt: downloading %s/%s%s', $this->url, $asset, PHP_EOL));
            Download::to($part, $this->url . '/' . $asset);
            $actual = hash_file('sha256', $part);
            if ($actual !== $expected) {
                throw new RuntimeException(sprintf(
                    '%s/%s has the checksum %s, and %s lists %s. It was not run',
                    $this->url,
                    $asset,
                    $actual,
                    self::CHECKSUMS,
                    $expected,
                ));
            }
            chmod($part, 0755);
            rename($part, $directory . '/' . $asset);
        } finally {
            clearstatcache();
            if (is_file($part)) {
                unlink($part);
            }
        }
    }

    private function checksum(string $asset, string $scratch): string
    {
        $url = $this->url . '/' . self::CHECKSUMS;
        Download::to($scratch, $url);
        preg_match_all('/^([0-9a-f]{64}) [ *](\S+)$/m', file_get_contents($scratch), $lines);
        $checksums = array_combine($lines[2], $lines[1]);
        if (isset($checksums[$asset])) {
            return $checksums[$asset];
        }

        $prefix = 'phpelt-' . $this->tag . '-';
        $platforms = preg_replace('/^' . preg_quote($prefix, '/') . '|\.exe$/', '', [$asset, ...$lines[2]]);
        throw new RuntimeException(sprintf(
            'phpelt %s has no binary for %s, by %s only for %s. Build it with '
            . '`go install github.com/stubbedev/phpelt@%1$s` and name the binary in %s',
            $this->tag,
            array_shift($platforms),
            $url,
            implode(', ', $platforms),
            Launcher::BINARY,
        ));
    }

    private static function make(string $directory): void
    {
        if (is_dir($directory)) {
            return;
        }
        $parent = dirname($directory);
        if ($parent !== $directory) {
            self::make($parent);
        }
        try {
            mkdir($directory);
        } catch (ErrorException $cause) {
            clearstatcache();
            if (!is_dir($directory)) {
                throw new RuntimeException(sprintf('cannot make %s: %s', $directory, $cause->getMessage()), 0, $cause);
            }
        }
    }
}
