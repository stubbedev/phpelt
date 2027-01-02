<?php

declare(strict_types=1);

namespace OpCov\PHPUnit;

use PHPUnit\Runner\Extension\Extension as Base;
use PHPUnit\Runner\Extension\Facade;
use PHPUnit\Runner\Extension\ParameterCollection;
use PHPUnit\TextUI\Configuration\Configuration;

/** Takes the place of the one in the package opcov/phpunit, which would want to measure as well. */
final class Extension implements Base
{
    public function bootstrap(Configuration $configuration, Facade $facade, ParameterCollection $parameters): void {}
}
