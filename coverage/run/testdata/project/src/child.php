<?php

declare(strict_types=1);

require __DIR__ . '/Shipping.php';

echo Fixture\Shipping::cost((int) $argv[1], 0);
