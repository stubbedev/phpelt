<?php

namespace App;

final class Guard
{
    public function check(bool $a, bool $b): int
    {
        if ($a) {
            $this->fail();
        }
        return $b ? 1 : 2;
    }

    private function fail(): never
    {
        throw new \LogicException();
    }
}
