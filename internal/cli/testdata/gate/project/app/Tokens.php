<?php

namespace App;

final class Tokens
{
    public function ensureTokensLeft(bool $left): void
    {
        if ($left) {
            return;
        }

        $this->throwUsedUp();
    }

    public function returning(): void
    {
        $this->log();
    }

    private function throwUsedUp(): never
    {
        throw new \RuntimeException('used up');
    }

    private function log(): void
    {
    }
}
