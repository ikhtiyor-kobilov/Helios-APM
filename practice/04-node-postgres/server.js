const express = require("express");
const { Pool } = require("pg");

const pool = new Pool({ connectionString: process.env.DATABASE_URL });
const app = express();
app.use(express.json());

app.get("/notes", async (req, res, next) => {
  try {
    const { rows } = await pool.query("SELECT id, text, created_at FROM notes ORDER BY id DESC LIMIT 20");
    res.json(rows);
  } catch (e) { next(e); }
});

app.post("/notes", async (req, res, next) => {
  try {
    if (!req.body?.text) return res.status(400).json({ error: "text kerak" });
    const { rows } = await pool.query("INSERT INTO notes(text) VALUES ($1) RETURNING id", [req.body.text]);
    res.status(201).json(rows[0]);
  } catch (e) { next(e); }
});

// Ataylab sekin: indeks yo'q ustun bo'yicha qidiruv + pg_sleep.
app.get("/report", async (req, res, next) => {
  try {
    const { rows } = await pool.query(
      "SELECT count(*) AS total, pg_sleep(random() * 1.5) FROM notes WHERE text ILIKE $1",
      ["%" + (req.query.q || "a") + "%"]
    );
    res.json({ total: Number(rows[0].total) });
  } catch (e) { next(e); }
});

// Ataylab buzuq SQL — baza xatosini ko'rish uchun.
app.get("/broken", async (req, res, next) => {
  try {
    await pool.query("SELECT * FROM notes_typo");
    res.json({});
  } catch (e) { next(e); }
});

app.use((err, req, res, next) => {
  console.error(err.message);
  res.status(500).json({ error: err.message });
});

app.listen(3000, () => console.log("notes :3000 da"));
