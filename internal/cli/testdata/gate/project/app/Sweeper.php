<?php

namespace App;

final class Sweeper
{
    private const int MAX_SWEEPS = 3;

    public function sweep(int $limit): int
    {
        $total = 0;
        for ($sweep = 1; $sweep <= self::MAX_SWEEPS; $sweep++) {
            $total += $sweep;
        }
        for ($late = 5; $late < self::MAX_SWEEPS; $late++) {
            $total += $late;
        }
        for ($bounded = 0; $bounded < $limit; $bounded++) {
            $total += $bounded;
        }
        return $total;
    }
}
