const amqp = require("amqplib");

const QUEUE = "order.created";

async function main() {
  const conn = await amqp.connect(process.env.AMQP_URL);
  const ch = await conn.createChannel();
  await ch.assertQueue(QUEUE, { durable: true });
  ch.prefetch(10);
  console.log("notifier tinglayapti");
  ch.consume(QUEUE, async (m) => {
    const event = JSON.parse(m.content.toString());
    await new Promise((r) => setTimeout(r, 50 + Math.random() * 200));
    console.log(`SMS yuborildi: buyurtma #${event.order_id}, ${event.amount} so'm`);
    ch.ack(m);
  });
}

main().catch((e) => {
  console.error(e);
  process.exit(1);
});
