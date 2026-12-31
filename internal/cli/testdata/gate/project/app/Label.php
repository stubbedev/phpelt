<?php

namespace App;

final class Label
{
    public function of(Suit $suit): string
    {
        return match ($suit) {
            Suit::Hearts => 'red',
            Suit::Spades => 'black',
        };
    }
}
