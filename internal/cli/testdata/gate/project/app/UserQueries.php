<?php

namespace App;

final class UserQueries
{
    public function isSsoUser(?bool $isSsoUser): string
    {
        return match ($isSsoUser) {
            null => 'all',
            true => 'sso',
            false => 'local',
        };
    }

    public function ofCleanType(?CleanType $cleanType): string
    {
        return match ($cleanType) {
            null => 'all',
            CleanType::ADMIN => 'admins',
            CleanType::NORMAL => 'normal',
        };
    }
}
