<?php

// Any PHP that the tests start reads this file, also one that is too old for the others.

namespace Phpelt\Coverage;

function setting($name)
{
    static $settings = null;
    if ($settings === null) {
        $settings = json_decode(file_get_contents(__DIR__ . '/settings.json'), true);
    }

    return $settings[$name];
}

if (\extension_loaded('opcov')) {
    require __DIR__ . '/process.php';
    require __DIR__ . '/runners.php';
    $process = new Process();
    if (!$process->belongsToATest()) {
        Runners::await($process);
    }
    unset($process);
} else {
    file_put_contents(
        setting('parts') . '/' . uniqid(getmypid() . '-', true) . setting('note'),
        json_encode(array('unmeasured' => PHP_BINARY . ' (PHP ' . PHP_VERSION . ')'))
    );
}
