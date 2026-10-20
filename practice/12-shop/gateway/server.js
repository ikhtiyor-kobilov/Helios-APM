const express = require("express");

const { CATALOG_URL, ORDERS_URL } = process.env;
const app = express();
app.use(express.json());

async function forward(res, url, init) {
  try {
    const r = await fetch(url, init);
    res.status(r.status).type("application/json").send(await r.text());
  } catch (e) {
    res.status(503).json({ error: `${new URL(url).host} javob bermadi: ${e.message}` });
  }
}

app.get("/api/products", (req, res) => forward(res, `${CATALOG_URL}/products`));
app.get("/api/products/:id", (req, res) => forward(res, `${CATALOG_URL}/products/${req.params.id}`));
app.post("/api/orders", (req, res) =>
  forward(res, `${ORDERS_URL}/orders`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req.body),
  })
);
app.get("/api/orders/:id", (req, res) => forward(res, `${ORDERS_URL}/orders/${req.params.id}`));

app.listen(3000, () => console.log("gateway :3000 da"));
