CREATE TABLE orders (
  id serial PRIMARY KEY,
  product_id int NOT NULL,
  qty int NOT NULL,
  amount bigint NOT NULL,
  payment_id text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
