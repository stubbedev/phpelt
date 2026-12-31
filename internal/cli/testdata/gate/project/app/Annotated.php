<?php

namespace App;

final class Annotated
{
    #[Route('/a')]
    #[Response]
    private function listFolders(): void
    {
    }
}
