const express = require("express");

const PRICING_URL = process.env.PRICING_URL;
const app = express();

app.get("/checkout/:productId", async (req, res) => {
  try {
    const r = await fetch(`${PRICING_URL}/price/${req.params.productId}`);
    if (!r.ok) return res.status(502).json({ error: `pricing ${r.status}` });
    const price = await r.json();
    res.json({ product: req.params.productId, total: price.amount * 1.12, currency: price.currency });
  } catch (e) {
    res.status(503).json({ error: e.message });
  }
});

app.listen(3000, () => console.log("web :3000 da"));
