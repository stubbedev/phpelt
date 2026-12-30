<?php

require __DIR__ . '/start.php';

if (\Phpelt\Coverage\setting('prepended') !== '') {
    require \Phpelt\Coverage\setting('prepended');
}
