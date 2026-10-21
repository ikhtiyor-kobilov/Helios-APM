const express = require("express");
const logger = require("pino")();

const app = express();
app.use(express.json());

const items = new Map([
  [1, { id: 1, name: "olma" }],
  [2, { id: 2, name: "nok" }],
]);

app.get("/", (req, res) => res.json({ message: "salom, HELIOS" }));

app.get("/items", (req, res) => res.json([...items.values()]));

app.get("/items/:id", (req, res) => {
  const item = items.get(Number(req.params.id));
  if (!item) return res.status(404).json({ error: "topilmadi" });
  res.json(item);
});

app.post("/items", (req, res) => {
  if (!req.body?.name) return res.status(400).json({ error: "name kerak" });
  const id = items.size + 1;
  items.set(id, { id, name: req.body.name });
  res.status(201).json(items.get(id));
});

app.get("/slow", async (req, res) => {
  await new Promise((r) => setTimeout(r, 300 + Math.random() * 1500));
  res.json({ status: "sekin" });
});


app.get("/error", () => {
  throw new Error("ataylab qilingan xato");
});

app.use((err, req, res, next) => {
  logger.error({ err, path: req.path }, "so'rov yiqildi");
  res.status(500).json({ error: "ichki xato" });
});

app.listen(3000, () => logger.info("node-hello :3000 da"));
