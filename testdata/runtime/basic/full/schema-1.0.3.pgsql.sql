create table "SCHEMA_VERSION__1_0_3" (id int);

CREATE TABLE orders (
    id bigint PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    note text
);

CREATE INDEX idx_orders_created ON orders (created_at);
ALTER TABLE orders CLUSTER ON idx_orders_created;
