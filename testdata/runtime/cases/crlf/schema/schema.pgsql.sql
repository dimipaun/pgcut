create table "SCHEMA_VERSION__1_0_1" (id int);

CREATE TABLE orders (
    id bigint PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_orders_created ON orders (created_at);
