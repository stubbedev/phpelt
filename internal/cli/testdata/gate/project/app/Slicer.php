<?php

namespace App;

final class Slicer
{
    /** @return non-empty-list<int> */
    private function ids(): array
    {
        return [1];
    }

    public function run(): void
    {
        foreach (array_slice($this->ids(), 0, -1) as $id) {
            echo $id;
        }
    }
}
