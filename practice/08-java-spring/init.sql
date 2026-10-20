CREATE TABLE books (id serial PRIMARY KEY, title text NOT NULL, author text NOT NULL);
CREATE TABLE loans (id serial PRIMARY KEY, book_id int NOT NULL REFERENCES books(id), taken_at timestamptz DEFAULT now());
INSERT INTO books(title, author) SELECT 'Kitob ' || g, 'Muallif ' || (g % 10) FROM generate_series(1, 200) g;
