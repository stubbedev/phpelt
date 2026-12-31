<?php

namespace App;

abstract class Sheets
{
    /** @return non-empty-list<string> */
    protected function sheetsFor(string $file): array
    {
        return array_filter([$file]);
    }
}
