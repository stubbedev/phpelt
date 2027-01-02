<?php

declare(strict_types=1);

namespace Phpelt\Composer;

use ErrorException;
use RuntimeException;

final class Download
{
    private const CONNECT_SECONDS = 30;
    private const STALL_SECONDS = 60;
    private const AGENT = 'phpelt';
    private const PROXY_PORT = 1080;

    public static function to(string $file, string $url): void
    {
        try {
            if (function_exists('curl_init')) {
                self::withCurl($file, $url);
            } else {
                copy($url, $file, stream_context_create(['http' => self::streamOptions($url)]));
            }
        } catch (ErrorException $cause) {
            self::fail($url, $cause->getMessage());
        }
    }

    private static function withCurl(string $file, string $url): void
    {
        $output = fopen($file, 'wb');
        try {
            $request = curl_init($url);
            curl_setopt_array($request, [
                CURLOPT_FILE => $output,
                CURLOPT_FOLLOWLOCATION => true,
                CURLOPT_FAILONERROR => true,
                CURLOPT_USERAGENT => self::AGENT,
                CURLOPT_CONNECTTIMEOUT => self::CONNECT_SECONDS,
                CURLOPT_LOW_SPEED_LIMIT => 1,
                CURLOPT_LOW_SPEED_TIME => self::STALL_SECONDS,
            ]);
            if (PHP_OS_FAMILY === 'Windows' && defined('CURLSSLOPT_NATIVE_CA')) {
                curl_setopt($request, CURLOPT_SSL_OPTIONS, CURLSSLOPT_NATIVE_CA);
            }
            if (!curl_exec($request)) {
                self::fail($url, curl_error($request));
            }
        } finally {
            fclose($output);
        }
    }

    /**
     * @return array<string, mixed>
     */
    private static function streamOptions(string $url): array
    {
        $options = ['user_agent' => self::AGENT, 'timeout' => self::STALL_SECONDS];
        $scheme = (string) parse_url($url, PHP_URL_SCHEME);
        $proxy = self::setting($scheme . '_proxy') ?? self::setting('all_proxy');
        if ($proxy === null || self::isDirect((string) parse_url($url, PHP_URL_HOST))) {
            return $options;
        }

        $parts = parse_url(strpos($proxy, '://') === false ? 'http://' . $proxy : $proxy);
        $transport = ['http' => 'tcp', 'https' => 'ssl'][$parts['scheme'] ?? ''] ?? null;
        if ($transport === null || !isset($parts['host'])) {
            throw new RuntimeException(sprintf(
                'cannot download %s: the proxy of %s is no HTTP proxy, which needs the PHP extension curl',
                $url,
                $scheme . '_proxy',
            ));
        }
        $options['proxy'] = $transport . '://' . $parts['host'] . ':' . ($parts['port'] ?? self::PROXY_PORT);
        $options['request_fulluri'] = $scheme === 'http';
        if (isset($parts['user'])) {
            $login = rawurldecode($parts['user']) . ':' . rawurldecode($parts['pass'] ?? '');
            $options['header'] = 'Proxy-Authorization: Basic ' . base64_encode($login);
        }

        return $options;
    }

    private static function isDirect(string $host): bool
    {
        foreach (explode(',', self::setting('no_proxy') ?? '') as $entry) {
            $domain = ltrim(trim($entry), '.');
            if ($domain === '*' || ($domain !== '' && preg_match('/(^|\.)' . preg_quote($domain, '/') . '$/iD', $host) === 1)) {
                return true;
            }
        }

        return false;
    }

    private static function setting(string $name): ?string
    {
        return Launcher::environment($name) ?? Launcher::environment(strtoupper($name));
    }

    /**
     * @return never
     */
    private static function fail(string $url, string $reason): void
    {
        throw new RuntimeException(sprintf(
            'cannot download %s: %s. %s can name a binary that is there already',
            $url,
            $reason,
            Launcher::BINARY,
        ));
    }
}
