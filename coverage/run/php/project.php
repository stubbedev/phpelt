<?php

// Writes what the settings of this PHP and those of the project's PHPUnit say.

use PHPUnit\TextUI\Configuration\Builder;
use PHPUnit\TextUI\Configuration\SourceMapper;
use SebastianBergmann\CodeCoverage\Version;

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
            $uncounted = static fn(object $entry): bool => method_exists($entry, 'includeInCodeCoverage') && !$entry->includeInCodeCoverage();
            $exact = false;
            $missing = [];
            $plain = static function (iterable $directories) use (&$exact, &$missing, $uncounted): array {
                $paths = [];
                foreach ($directories as $directory) {
                    $path = $directory->path();
                    $pattern = strpbrk($path, '*?[') !== false;
                    $exact = $exact || $pattern || $directory->prefix() !== '' || $directory->suffix() !== '.php' || $uncounted($directory);
                    if (is_dir($path)) {
                        $paths[] = $path;
                    } elseif (!$pattern) {
                        $missing[] = $path;
                    }
                }

                return $paths;
            };
            $files = static function (iterable $files) use (&$exact, &$missing, $uncounted): array {
                $paths = [];
                foreach ($files as $file) {
                    $exact = $exact || $uncounted($file);
                    if (is_file($file->path())) {
                        $paths[] = $file->path();
                    } else {
                        $missing[] = $file->path();
                    }
                }

                return $paths;
            };
            $found['include'] = [...$plain($source->includeDirectories()), ...$files($source->includeFiles())];
            $found['exclude'] = [...$plain($source->excludeDirectories()), ...$files($source->excludeFiles())];
            $found['missing'] = $missing;
            $found['selected'] = count($source->includeDirectories()) + count($source->includeFiles()) > 0;
            if ($exact) {
                // The extension takes whole directories, so other choices are given file by file.
                $mapper = new SourceMapper();
                $mapped = method_exists($mapper, 'mapForCodeCoverage') ? $mapper->mapForCodeCoverage($source) : $mapper->map($source);
                $found['include'] = array_map(strval(...), array_keys($mapped));
                $found['exclude'] = [];
            }
            if ($configuration->hasConfigurationFile()) {
                $found['file'] = $configuration->configurationFile();
            }
            $is = static fn(string $what): bool => method_exists($configuration, $what) && $configuration->$what();
            $registered = array_column($configuration->extensionBootstrappers(), 'className');
            if ($is('hasCoverageDriver')) {
                $registered[] = $configuration->coverageDriver();
            }
            $found['registered'] = array_values(array_filter($registered, static fn(string $class): bool => str_starts_with(ltrim($class, '\\'), 'OpCov\PHPUnit\\')));
            $reports = [];
            foreach ([
                'clover' => 'Clover', 'cobertura' => 'Cobertura', 'crap4j' => 'Crap4j', 'html' => 'Html', 'jsonl' => 'Jsonl',
                'openclover' => 'OpenClover', 'php' => 'Php', 'phpunit-xml' => 'Xml', 'text' => 'Text',
            ] as $format => $name) {
                if ($is('hasCoverage' . $name)) {
                    $reports[$format] = $configuration->{'coverage' . $name}();
                }
            }
            if ($reports !== []) {
                $found['wanted'] = [
                    'reports' => $reports,
                    'release' => Version::id(),
                    'paths' => $configuration->pathCoverage(),
                    'everything' => $configuration->disableCodeCoverageIgnore(),
                    'deprecated' => $configuration->ignoreDeprecatedCodeUnitsFromCodeCoverage(),
                    'untargeted' => $is('disableCoverageTargeting'),
                    'strict' => $configuration->strictCoverage(),
                    'threshold' => $configuration->coverageCrap4jThreshold(),
                    'summary' => $configuration->coverageTextShowOnlySummary(),
                    'uncovered' => $configuration->coverageTextShowUncoveredFiles(),
                    'without_source' => !$configuration->coverageXmlIncludeSource(),
                    'gaps_only' => $is('coverageJsonlGapsOnly'),
                ];
            }
        }
    } catch (Throwable $e) {
        $found['problem'] = $e->getMessage();
    }
    file_put_contents($result, json_encode($found, JSON_THROW_ON_ERROR));
})(...array_slice($argv, 1));
