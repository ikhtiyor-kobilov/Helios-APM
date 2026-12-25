# Python ilovani SIRIUS'ga ulash

Python'da kodga tegmaysiz. `opentelemetry-instrument` jarayonni o'rab ishga
tushiradi va import paytida qo'llab-quvvatlanadigan kutubxonalarga patch qo'yadi:
Django, Flask, FastAPI, requests, httpx, psycopg, SQLAlchemy, redis, celery, va
boshqalar.

Avval [README.md](README.md) dagi 1–3 qadamlarni bajaring.

## 1. Paketlar

```bash
pip install opentelemetry-distro opentelemetry-exporter-otlp
# Muhitda topilgan har bir kutubxona uchun alohida instrumentatsiya paketini o'rnatadi.
opentelemetry-bootstrap -a install
```

`opentelemetry-bootstrap` o'sha paytda o'rnatilgan kutubxonalarga qaraydi.
Yangi bog'liqlik qo'shsangiz (masalan `redis`) va uni trace'da ko'rmoqchi
bo'lsangiz, buyruqni qayta ishga tushiring.

## 2. Muhit

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT="http://SIRIUS-HOST:4318"
export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer <kalit>"
export OTEL_SERVICE_NAME="checkout"
export OTEL_RESOURCE_ATTRIBUTES="service.namespace=shop,deployment.environment=production,service.version=v2.4.1"
```

## 3. Ishga tushirish

```bash
opentelemetry-instrument python app.py
```

Server ostida ham xuddi shunday o'raladi:

```bash
opentelemetry-instrument gunicorn -w 4 app:application
opentelemetry-instrument uvicorn main:app --host 0.0.0.0 --port 8000
opentelemetry-instrument celery -A tasks worker
```

`gunicorn` uchun muhim: `preload_app` yoqilgan bo'lsa fork'dan keyin
eksporter thread'i ishlamay qolishi mumkin. Muammo ko'rsangiz `preload_app`
ni o'chiring yoki `post_fork` hook'ida provider'ni qayta ishga tushiring.

## 4. Loglar

```bash
export OTEL_LOGS_EXPORTER="otlp"
```

`opentelemetry-bootstrap` o'rnatgan `opentelemetry-instrumentation-logging`
standart `logging` moduli yozuvlarini OTLP'ga chiqaradi va har biriga
joriy trace_id/span_id ni qo'shadi — konsolda so'rovdan uning loglariga
to'g'ridan-to'g'ri o'tiladi. `print()` chiqmaydi.

Eski qo'llanmalardagi `OTEL_PYTHON_LOGGING_AUTO_INSTRUMENTATION_ENABLED` ni
**qo'ymang**: yangi versiyalarda (0.67b2 da tekshirilgan) u shu paketni chetlab
o'tadi va loglar umuman kelmay qoladi. Loglar faqat shu o'zgaruvchi bilan
kelayotgan bo'lsa, OpenTelemetry paketlari eski: ularni yangilab, keyin
o'zgaruvchini olib tashlang.

## 5. Metrikalar

```bash
export OTEL_METRICS_EXPORTER="otlp"
export OTEL_METRIC_EXPORT_INTERVAL="15000"
```

## 6. Qo'lda span

```python
from opentelemetry import trace

tracer = trace.get_tracer("checkout")
with tracer.start_as_current_span("narxni hisoblash") as span:
    span.set_attribute("cart.items", len(items))
    ...
```

Atribut sifatida shaxsiy ma'lumot yozmang: span atributlari saqlanadi va
konsolda ko'rinadi.

## 7. Profillar

Python uchun `py-spy` pprof formatida yozadi:

```bash
py-spy record -o cpu.pprof --format pprof --duration 30 --pid $(pgrep -f app.py)
curl -XPOST "http://SIRIUS-HOST:8080/api/v1/ingest/profiles?service=checkout&type=cpu" \
  -H "Authorization: Bearer <kalit>" --data-binary @cpu.pprof
```

## Tuzoqlar

- `opentelemetry-instrument` siz `python app.py` desangiz hech narsa
  ulanmaydi va xato ham chiqmaydi — jim qoladi.
- Docker'da `ENTRYPOINT` ni o'zgartirishni unutmang:
  `ENTRYPOINT ["opentelemetry-instrument", "gunicorn", ...]`.
- Alpine/musl ba'zi instrumentatsiya g'ildiraklariga mos kelmaydi; iloji
  bo'lsa `python:3.x-slim` (glibc) obrazidan foydalaning.
