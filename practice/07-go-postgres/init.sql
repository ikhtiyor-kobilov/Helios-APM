CREATE TABLE accounts (id serial PRIMARY KEY, owner text NOT NULL, balance bigint NOT NULL CHECK (balance >= 0));
INSERT INTO accounts(owner, balance) SELECT 'mijoz-' || g, 100000 FROM generate_series(1, 50) g;
