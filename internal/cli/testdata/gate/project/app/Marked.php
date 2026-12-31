<?php

namespace App;

final class Marked
{
    public function pick(CleanType $type, ?CleanType $maybe, bool $flag): string
    {
        if ($flag) { // opcov: impossible IfFalse every caller passes true
            $type = $type ?? CleanType::ADMIN; // opcov: impossible CoalesceFallback the type is never null
        }

        return ($maybe ?? $type)->value; // opcov: impossible CoalesceFallback maybe is set whenever this runs
    }

    public function arm(int $count): string
    {
        return match ($count) { // opcov: impossible MatchArm(1) a count is never one here
            0 => 'none',
            1 => 'one',
            default => 'many',
        };
    }
}
