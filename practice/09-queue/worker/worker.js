const amqp = require("amqplib");

const QUEUE = "emails";
const FAIL_RATE = Number(process.env.FAIL_RATE || "0.1");

async function sendEmail(msg) {
  await new Promise((r) => setTimeout(r, 100 + Math.random() * 400));
  if (Math.random() < FAIL_RATE) throw new Error(`SMTP rad etdi: ${msg.email}`);
}

async function main() {
  const conn = await amqp.connect(process.env.AMQP_URL);
  const ch = await conn.createChannel();
  await ch.assertQueue(QUEUE, { durable: true });
  ch.prefetch(5);
  console.log("worker navbatni tinglayapti");
  ch.consume(QUEUE, async (m) => {
    const msg = JSON.parse(m.content.toString());
    try {
      await sendEmail(msg);
      console.log(`yuborildi ${msg.email}`);
      ch.ack(m);
    } catch (e) {
      console.error(e.message);
      ch.nack(m, false, false); // qayta navbatga qo'ymaymiz — xabar yo'qoladi
    }
  });
}

main().catch((e) => {
  console.error(e);
  process.exit(1);
});
