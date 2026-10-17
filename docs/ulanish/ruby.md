# Ruby ilovani HELIOS'ga ulash

Ruby'da bitta initializer fayli kerak. `instrumentation-all` yuklangan har bir
kutubxonani o'z-o'zidan o'raydi: Rails, Rack, Sinatra, Net::HTTP, pg, mysql2,
redis, Sidekiq.

Avval [README.md](README.md) dagi 1–3 qadamlarni bajaring.

## 1. Gem'lar

```bash
bundle add opentelemetry-sdk opentelemetry-exporter-otlp opentelemetry-instrumentation-all
```

## 2. Muhit

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT="http://HELIOS-HOST:4318"
export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer <kalit>"
export OTEL_SERVICE_NAME="checkout"
export OTEL_RESOURCE_ATTRIBUTES="service.namespace=shop,deployment.environment=production,service.version=v2.4.1"
```

Ruby eksporteri `OTEL_EXPORTER_OTLP_ENDPOINT` ga yo'lni o'zi qo'shadi
(`/v1/traces`) — qo'lda yozmang.

## 3. Kod — `config/initializers/opentelemetry.rb`

```ruby
require "opentelemetry/sdk"
require "opentelemetry/exporter/otlp"
require "opentelemetry/instrumentation/all"

OpenTelemetry::SDK.configure do |c|
  c.service_name = "checkout"
  # use_all yuklangan har bir kutubxona uchun instrumentatsiyani o'rnatadi,
  # shuning uchun bu fayl framework ko'tarilgandan keyin turishi kerak.
  c.use_all
end
```

Rails'da `config/initializers/` aynan shu joy. Sinatra yoki oddiy Rack'da bu
kodni `config.ru` da, ilova `require` qilingandan **keyin** chaqiring.

## 4. Sidekiq va fork qiluvchi serverlar

Puma `workers` bilan yoki Unicorn ishlatilsa, eksporter fork'dan keyin qayta
ishga tushishi kerak:

```ruby
# config/puma.rb
on_worker_boot do
  OpenTelemetry.tracer_provider.force_flush
end
```

Sidekiq uchun `instrumentation-all` ichidagi Sidekiq instrumentatsiyasi
ishlaydi, lekin jarayon tugashida flush qilishni unutmang:

```ruby
at_exit { OpenTelemetry.tracer_provider.shutdown }
```

## 5. Loglar

Ruby'da OTLP log SDK'si hali barqaror emas. Ikki amaliy yo'l:

1. Log'ga trace_id ni o'zingiz qo'shing va loglarni **collector**'ning
   `filelog` receiver'i orqali yuboring ([collector.md](collector.md)):

```ruby
Rails.logger.formatter = proc do |sev, time, _prog, msg|
  span = OpenTelemetry::Trace.current_span.context
  "#{time.iso8601} #{sev} trace_id=#{span.hex_trace_id} #{msg}\n"
end
```

2. Yoki `opentelemetry-logs-sdk` ni eksperimental holatda sinab ko'ring.

Birinchi yo'l prodda ishonchliroq va HELIOS'da trace↔log korrelyatsiyasi
ishlaydi, chunki bog'lovchi narsa — yozuvdagi trace_id.

## 6. Qo'lda span

```ruby
tracer = OpenTelemetry.tracer_provider.tracer("checkout")
tracer.in_span("narxni hisoblash", attributes: { "cart.items" => items.size }) do
  ...
end
```

## Tuzoqlar

- `use_all` framework'dan oldin chaqirilsa, o'raladigan narsa hali
  yuklanmagan bo'ladi va instrumentatsiya jim o'tkazib yuboriladi.
- `service_name` ni ham kodda, ham `OTEL_SERVICE_NAME` da berilsa, kod
  ustun turadi.
- Rake vazifalari qisqa yashaydi: oxirida `force_flush` chaqirmasangiz
  span'lar yo'qoladi.
