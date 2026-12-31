<?php

namespace App;

final class Doubled
{
    public function of(array $numbers): array
    {
        return array_map(fn (int $number): ?int => $number * 2, $numbers);
    }
}
