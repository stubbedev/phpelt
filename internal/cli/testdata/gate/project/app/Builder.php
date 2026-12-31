<?php

namespace App;

final class Builder extends Sheets
{
    /** @return positive-int */
    private function width(): int
    {
        return 1;
    }

    public function build(array $files, array $rows): array
    {
        $out = [];
        foreach ($this->sheetsFor('x') as $sheet) {
            $out[] = $sheet;
        }
        foreach ($rows as $row) { // opcov: non-empty rows come from a fixed table
            $out[] = $row;
        }
        foreach ($files as $file) {
            $out[] = $file;
        }
        // opcov: non-empty the loop that stood here is gone
        return $out;
    }
}
