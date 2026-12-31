<?php

// Writes what the settings of this PHP and those of the project's PHPUnit say.

use PHPUnit\TextUI\Configuration\Builder;
use PHPUnit\TextUI\Configuration\SourceMapper;

(static function (string $result, string $phpunit, string ...$options): void {
    $scanned = getenv('PHP_INI_SCAN_DIR');
    $found = ['scanned' => $scanned === false ? null : $scanned, 'prepended' => (string) ini_get('auto_prepend_file')];
    $settings = [php_ini_loaded_file(), ...array_map(trim(...), explode(',', (string) php_ini_scanned_files()))];
    $found['settings'] = array_values(array_filter($settings));
    try {
        if ($phpunit !== '') {
            // The archive of PHPUnit takes variables of its own away again.
            (static fn() => require func_get_arg(0))($phpunit);
        }
        if (class_exists(Builder::class)) {
            $configuration = (new Builder())->build(['phpunit', ...$options]);
            $source = $configuration->source();
            $plain = static function (iterable $directories) use (&$exact): array {
                $paths = [];
                foreach ($directories as $directory) {
                    $path = $directory->path();
                    $exact = $exact || $directory->prefix() !== '' || $directory->suffix() !== '.php' || strpbrk($path, '*?[') !== false;
                    if (is_dir($path)) {
                        $paths[] = $path;
                    }
                }

                return $paths;
            };
            $files = static function (iterable $files): array {
                $paths = [];
                foreach ($files as $file) {
                    if (is_file($file->path())) {
                        $paths[] = $file->path();
                    }
                }

                return $paths;
            };
            $exact = false;
            $found['include'] = [...$plain($source->includeDirectories()), ...$files($source->includeFiles())];
            $found['exclude'] = [...$plain($source->excludeDirectories()), ...$files($source->excludeFiles())];
            $found['selected'] = count($source->includeDirectories()) + count($source->includeFiles()) > 0;
            if ($exact) {
                // The extension takes whole directories, so other choices are given file by file.
                $found['include'] = array_map(strval(...), array_keys((new SourceMapper())->map($source)));
                $found['exclude'] = [];
            }
            if ($configuration->hasConfigurationFile()) {
                $found['file'] = $configuration->configurationFile();
            }
        }
    } catch (Throwable $e) {
        $found['problem'] = $e->getMessage();
    }
    file_put_contents($result, json_encode($found, JSON_THROW_ON_ERROR));
})(...array_slice($argv, 1));
