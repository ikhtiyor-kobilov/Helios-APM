// Fulfils each order. kafkajs's instrumentation starts the consumer's
// process span from the message headers: a child of the producer span, not a
// linked root as confluent-kafka writes it.
const { Kafka } = require('kafkajs')

const kafka = new Kafka({ clientId: 'fulfilment-node', brokers: [process.env.BOOTSTRAP] })
const consumer = kafka.consumer({ groupId: 'fulfilment-node' })

async function main() {
  await consumer.connect()
  await consumer.subscribe({ topic: 'orders-node', fromBeginning: true })
  await consumer.run({
    eachMessage: async () => {
      await new Promise((resolve) => setTimeout(resolve, 50)) // the work
    },
  })
}

main().catch((error) => {
  console.error(error)
  process.exit(1)
})
