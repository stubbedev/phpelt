<?php

namespace PHPUnit\Framework\Attributes;

#[\Attribute]
final readonly class DataProvider
{
    public function __construct(private string $methodName)
    {
    }
}

#[\Attribute]
final readonly class DataProviderExternal
{
    public function __construct(private string $className, private string $methodName)
    {
    }
}

#[\Attribute]
final readonly class Depends
{
    public function __construct(private string $methodName)
    {
    }
}
