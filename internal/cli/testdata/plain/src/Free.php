<?php

namespace Shop;

final class Free implements Rate
{
    public function of(int $cents): int
    {
        return 0;
    }
}
