<?php

namespace App;

enum Suit: string
{
    case Hearts = 'h';
    case Spades = 's';

    public function label(): string
    {
        return match ($this) {
            self::Hearts => 'Hearts',
            self::Spades => 'Spades',
        };
    }

    public function isRed(): bool
    {
        return match ($this) {
            self::Hearts => true,
        };
    }
}
