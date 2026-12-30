<?php
$result = [
    'loaded' => extension_loaded('opcov'),
    'php' => PHP_VERSION,
    'zts' => ZEND_THREAD_SAFE,
    'sapi' => PHP_SAPI,
    'ini_file' => php_ini_loaded_file() ?: null,
    'scanned_files' => php_ini_scanned_files() ?: null,
];
if ($result['loaded']) {
    $result['version'] = \opcov\version();
    try {
        \opcov\ensure_can_collect();
        \opcov\start();
        require __DIR__ . '/probe.php';
        phpelt_doctor_probe(true);
        \opcov\stop('probe');
        \opcov\reset();
        \opcov\write_report(__DIR__ . '/report.json', ['absolute_paths' => true]);
        $result['reported'] = true;
    } catch (\Throwable $e) {
        $result['refusal'] = get_class($e) . ': ' . $e->getMessage();
    }
    $result['status'] = \opcov\get_status();
}
file_put_contents($argv[1], json_encode($result, JSON_THROW_ON_ERROR));
