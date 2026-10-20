CREATE TABLE notes (
  id serial PRIMARY KEY,
  text text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO notes(text) SELECT 'eslatma ' || g FROM generate_series(1, 5000) g;
