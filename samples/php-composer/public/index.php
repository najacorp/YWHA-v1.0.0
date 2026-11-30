<?php
declare(strict_types=1);
require dirname(__DIR__) . '/vendor/autoload.php';
header('Content-Type: text/plain; charset=utf-8');
echo "Faro · Composer " . (interface_exists(Psr\Log\LoggerInterface::class) ? "OK" : "indisponível") . "\n";
