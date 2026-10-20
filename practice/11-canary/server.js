const express = require("express");

const VERSION = process.env.APP_VERSION || "1.0.0";
// v2 dagi "yangi feature" — ataylab sekinroq va ba'zan yiqiladi.
const BUGGY = VERSION.startsWith("2.");
const app = express();

app.get("/quote", async (req, res) => {
  const base = BUGGY ? 250 : 30;
  await new Promise((r) => setTimeout(r, base + Math.random() * 50));
  if (BUGGY && Math.random() < 0.08) {
    return res.status(500).json({ error: "yangi narx formulasi xato berdi", version: VERSION });
  }
  res.json({ rate: 12650 + Math.round(Math.random() * 20), version: VERSION });
});

app.get("/version", (req, res) => res.json({ version: VERSION }));

app.listen(3000, () => console.log(`fx ${VERSION} :3000 da`));
