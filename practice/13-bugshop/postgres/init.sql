CREATE TABLE users (id serial PRIMARY KEY, name text NOT NULL, vip boolean NOT NULL DEFAULT false);
CREATE TABLE products (id serial PRIMARY KEY, name text NOT NULL, price numeric(10,2) NOT NULL, stock int NOT NULL);
CREATE TABLE orders (id serial PRIMARY KEY, user_id int NOT NULL REFERENCES users(id), total numeric(12,2) NOT NULL, created_at timestamptz NOT NULL DEFAULT now());
-- order_items(order_id) va orders(user_id) da indeks yo'q — ataylab
CREATE TABLE order_items (id serial PRIMARY KEY, order_id int NOT NULL, product_id int NOT NULL, qty int NOT NULL, note text, created_at timestamptz NOT NULL DEFAULT now());

INSERT INTO users (name, vip) SELECT 'user-' || g, g <= 10 FROM generate_series(1, 1000) g;
INSERT INTO products (name, price, stock)
  SELECT (ARRAY['Choynak','Non','Paxta yog''i','Guruch','Choy','Shakar','Olma','Qovun','Telefon','Noutbuk'])[1 + g % 10] || ' #' || g,
         round((5 + random() * 300)::numeric, 2), 1000000
  FROM generate_series(1, 50) g;
-- VIP mijozlar (1..10) har biri 400 ta buyurtma, qolganlari tasodifiy
INSERT INTO orders (user_id, total, created_at)
  SELECT 1 + (g % 10), round((random() * 900)::numeric, 2), now() - random() * interval '90 days' FROM generate_series(1, 4000) g;
INSERT INTO orders (user_id, total, created_at)
  SELECT 11 + floor(random() * 990)::int, round((random() * 900)::numeric, 2), now() - random() * interval '90 days' FROM generate_series(1, 20000) g;
INSERT INTO order_items (order_id, product_id, qty, note, created_at)
  SELECT o.id, 1 + floor(random() * 50)::int, 1 + floor(random() * 4)::int,
         CASE WHEN random() < 0.1 THEN 'gift wrap please' ELSE md5(random()::text) END, o.created_at
  FROM orders o, generate_series(1, 3);
ANALYZE;
