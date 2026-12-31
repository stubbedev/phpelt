<?php

namespace App;

final class Offers
{
    public function hasPicksFor(int $type): bool
    {
        return match (true) {
            $type === 1,
            $type === 2,
            $type === 3,
            $type === 4 => true,
            default => false,
        };
    }
}
