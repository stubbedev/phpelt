<?php

namespace Shop;

class Cart
{
    /** @var list<int> */
    private array $items = [];

    public function __construct(private Rate $rate)
    {
    }

    public function add(float $price): void
    {
        $this->items[] = cents($price);
    }

    public function total(): int
    {
        $sum = array_sum($this->items);

        return $sum + $this->rate->of($sum);
    }

    public function isEmpty(): bool
    {
        return $this->items === [];
    }
}
