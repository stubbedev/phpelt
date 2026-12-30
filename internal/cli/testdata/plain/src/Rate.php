<?php

namespace Shop;

interface Rate
{
    public function of(int $cents): int;
}
