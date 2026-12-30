<?php

namespace Shop;

final class Book
{
    public function price(int $count): int
    {
        return $count * 2;
    }
}

function total(Book $book): string
{
    return $book->price(3) + $book->missing();
}
