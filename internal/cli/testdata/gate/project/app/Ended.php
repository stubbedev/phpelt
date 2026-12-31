<?php

namespace App;

final class Ended
{
    public function abort(): void
    {
        $this->fail();
    } // opcov: impossible fail() always throws

    public function stop(): void
    {
        $this->halt();
    } // opcov: impossible halt() never returns

    private function fail(): void
    {
        throw new \RuntimeException('failed');
    }

    private function halt(): never
    {
        throw new \RuntimeException('halted');
    }
}
