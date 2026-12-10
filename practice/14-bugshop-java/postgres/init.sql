-- bugshop-java ma'lumotlari

CREATE TABLE products (
    id    integer PRIMARY KEY,
    code  text NOT NULL UNIQUE,
    name  text NOT NULL,
    price numeric(10,2) NOT NULL,
    stock integer NOT NULL
);

CREATE TABLE orders (
    id         bigserial PRIMARY KEY,
    user_id    integer NOT NULL,
    total      numeric(12,2) NOT NULL,
    coupon     text,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX orders_user_idx ON orders (user_id);

CREATE TABLE order_items (
    id         bigserial PRIMARY KEY,
    order_id   bigint NOT NULL,
    product_id integer NOT NULL,
    qty        integer NOT NULL,
    price      numeric(10,2) NOT NULL,
    label      text NOT NULL DEFAULT ''
);
CREATE INDEX order_items_order_idx ON order_items (order_id);

CREATE TABLE shipments (
    id         bigserial PRIMARY KEY,
    order_id   bigint NOT NULL,
    total      numeric(12,2) NOT NULL,
    status     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO products (id, code, name, price, stock)
SELECT i,
       'P-' || lpad(i::text, 4, '0'),
       (ARRAY['Choy', 'Non', 'Guruch', 'Olma', 'Sut', 'Asal', 'Yong''oq', 'Qand', 'Un', 'Tuz'])[1 + (i - 1) % 10]
           || ' ' || ((i - 1) / 10 + 1),
       round((5 + random() * 395)::numeric, 2),
       (random() * 500)::int
FROM generate_series(1, 40) AS i;

-- Eski buyurtmalar: hisobot uchun katta tarix (foydalanuvchilar 2000+).
INSERT INTO orders (user_id, total, coupon, created_at)
SELECT 2000 + (random() * 48000)::int,
       round((10 + random() * 900)::numeric, 2),
       NULL,
       now() - (random() * interval '700 days')
FROM generate_series(1, 100000);

-- Doimiy mijozlar: 1–10 da ko'p, 11–1000 da oz buyurtma.
INSERT INTO orders (user_id, total, coupon, created_at)
SELECT u, round((10 + random() * 900)::numeric, 2), NULL, now() - (random() * interval '365 days')
FROM generate_series(1, 10) AS u, generate_series(1, 60);
INSERT INTO orders (user_id, total, coupon, created_at)
SELECT u, round((10 + random() * 900)::numeric, 2), NULL, now() - (random() * interval '365 days')
FROM generate_series(11, 1000) AS u, generate_series(1, 3);

INSERT INTO order_items (order_id, product_id, qty, price, label)
SELECT o.id,
       1 + (random() * 39)::int,
       1 + (random() * 2)::int,
       round((5 + random() * 395)::numeric, 2),
       CASE WHEN random() < 0.01 THEN 'gift wrap' ELSE 'standard' END
FROM orders o, generate_series(1, 4);

ANALYZE;
