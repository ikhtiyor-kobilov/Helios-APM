"""Places an order a second: a server span, then a Kafka produce inside it."""
import json
import os
import time

from confluent_kafka import Producer
from opentelemetry import trace
from opentelemetry.instrumentation.confluent_kafka import ConfluentKafkaInstrumentor

tracer = trace.get_tracer("order-api")
producer = ConfluentKafkaInstrumentor().instrument_producer(
    Producer({"bootstrap.servers": os.environ["BOOTSTRAP"]})
)

n = 0
while True:
    n += 1
    with tracer.start_as_current_span("POST /orders", kind=trace.SpanKind.SERVER) as span:
        span.set_attribute("http.request.method", "POST")
        span.set_attribute("http.route", "/orders")
        span.set_attribute("http.response.status_code", 202)
        producer.produce("orders", json.dumps({"order": n}).encode())
        producer.flush()
    time.sleep(1)
