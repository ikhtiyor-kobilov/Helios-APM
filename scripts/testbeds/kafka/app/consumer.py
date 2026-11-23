"""Fulfils each order. Its consume span links back to the producer's."""
import os
import time

from confluent_kafka import Consumer
from opentelemetry.instrumentation.confluent_kafka import ConfluentKafkaInstrumentor

consumer = ConfluentKafkaInstrumentor().instrument_consumer(
    Consumer({
        "bootstrap.servers": os.environ["BOOTSTRAP"],
        "group.id": "fulfilment",
        "auto.offset.reset": "earliest",
    })
)
consumer.subscribe(["orders"])
while True:
    msg = consumer.poll(1.0)
    if msg is None or msg.error():
        continue
    time.sleep(0.05)  # the work
