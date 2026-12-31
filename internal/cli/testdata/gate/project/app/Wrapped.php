<?php

namespace App;

final class Wrapped
{
    public function chosen(bool $flag): ?self
    {
        if ((($made = $this->made()))) {
            return $made;
        } elseif (( ($other = $this->made()) )) {
            return $other;
        }
        return null;
    }

    private function made(): self
    {
        return $this;
    }
}
