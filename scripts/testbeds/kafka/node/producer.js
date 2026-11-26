// Places an order a second: a server span, then a kafkajs send inside it.
// The kafkajs instrumentation writes a producer span and puts the trace
// context in the message headers.
const { trace, SpanKind } = require('@opentelemetry/api')
const { Kafka } = require('kafkajs')

const tracer = trace.getTracer('order-api-node')
const kafka = new Kafka({ clientId: 'order-api-node', brokers: [process.env.BOOTSTRAP] })
const producer = kafka.producer()

async function main() {
  await producer.connect()
  for (let n = 1; ; n += 1) {
    await tracer.startActiveSpan('POST /orders', { kind: SpanKind.SERVER }, async (span) => {
      span.setAttribute('http.request.method', 'POST')
      span.setAttribute('http.route', '/orders')
      span.setAttribute('http.response.status_code', 202)
      await producer.send({ topic: 'orders-node', messages: [{ value: JSON.stringify({ order: n }) }] })
      span.end()
    })
    await new Promise((resolve) => setTimeout(resolve, 1000))
  }
}

main().catch((error) => {
  console.error(error)
  process.exit(1)
})
