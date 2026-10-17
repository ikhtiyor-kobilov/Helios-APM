# PHP ilovani HELIOS'ga ulash

PHP'da avtomatik instrumentatsiya `opentelemetry` PECL kengaytmasi orqali
ishlaydi: u funksiya chaqiruvlariga hook qo'yadi, ustiga composer'dagi
`opentelemetry-auto-*` paketlari Laravel, Symfony, Slim, PDO, Guzzle kabi
kutubxonalarni o'raydi.

Avval [README.md](README.md) dagi 1–3 qadamlarni bajaring.

## 1. Kengaytma va paketlar

```bash
pecl install opentelemetry
echo "extension=opentelemetry.so" >> "$(php -i | grep '^Loaded Configuration File' | cut -d'>' -f2 | tr -d ' ')"

composer require \
  open-telemetry/sdk \
  open-telemetry/exporter-otlp \
  open-telemetry/opentelemetry-auto-slim \
  open-telemetry/opentelemetry-auto-laravel
```

Framework'ingizga mos `auto-*` paketni oling: `opentelemetry-auto-laravel`,
`-symfony`, `-slim`, `-psr18`, `-pdo`.

HTTP eksporti uchun PSR-18 klient ham kerak, masalan:

```bash
composer require guzzlehttp/guzzle php-http/guzzle7-adapter
```

## 2. Muhit

```bash
export OTEL_PHP_AUTOLOAD_ENABLED=true
export OTEL_EXPORTER_OTLP_ENDPOINT="http://HELIOS-HOST:4318"
export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer <kalit>"
export OTEL_SERVICE_NAME="checkout"
export OTEL_RESOURCE_ATTRIBUTES="service.namespace=shop,deployment.environment=production,service.version=v2.4.1"
```

FPM ostida `export` yetarli emas — o'zgaruvchilar pool konfiguratsiyasida
berilishi kerak:

```ini
; /etc/php/8.3/fpm/pool.d/www.conf
env[OTEL_PHP_AUTOLOAD_ENABLED] = true
env[OTEL_EXPORTER_OTLP_ENDPOINT] = http://HELIOS-HOST:4318
env[OTEL_EXPORTER_OTLP_PROTOCOL] = http/protobuf
env[OTEL_EXPORTER_OTLP_HEADERS] = Authorization=Bearer <kalit>
env[OTEL_SERVICE_NAME] = checkout
```

## 3. Qayta ishga tushiring

```bash
systemctl restart php-fpm
```

Kengaytma **web server ishlatadigan** `php.ini` da yoqilgan bo'lishi kerak.
CLI va FPM ko'pincha ikki xil `php.ini` o'qiydi — `php -i` CLI'nikini
ko'rsatadi. Tekshirish:

```bash
php -m | grep opentelemetry              # CLI
php-fpm -i | grep opentelemetry          # FPM
```

## 4. Loglar

Monolog uchun OTel handler bor:

```bash
composer require open-telemetry/opentelemetry-logger-monolog
```

Laravel'da `config/logging.php` ga shu handler'ni qo'shsangiz, har bir yozuv
joriy span'ning trace_id si bilan keladi.

## 5. Eksport modeli haqida

PHP'da jarayon so'rov bilan tugaydi, shuning uchun span'lar so'rov oxirida
sinxron yuboriladi. Bu har bir so'rovga kechikish qo'shadi. Yuklamali
prodda to'g'ri yechim — HELIOS'ga to'g'ridan-to'g'ri emas, **local
collector**'ga eksport qilish (`http://localhost:4318`), u esa paketlab
HELIOS'ga yuboradi. [collector.md](collector.md) ga qarang.

## 6. Qo'lda span

```php
$tracer = \OpenTelemetry\API\Globals::tracerProvider()->getTracer('checkout');
$span = $tracer->spanBuilder('narxni hisoblash')->startSpan();
$scope = $span->activate();
try { /* ... */ } finally { $scope->detach(); $span->end(); }
```

## Tuzoqlar

- `OTEL_PHP_AUTOLOAD_ENABLED=true` bo'lmasa kengaytma yuklangan bo'lsa ham
  hech narsa yuborilmaydi.
- PSR-18 klient o'rnatilmagan bo'lsa eksporter jimgina ishlamaydi.
- OPcache bilan hook'lar birinchi so'rovda qo'yiladi — birinchi trace kechroq
  paydo bo'lishi mumkin.
