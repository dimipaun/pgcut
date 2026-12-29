DROP TABLE "SCHEMA_VERSION__1_0_2";
CREATE TABLE "SCHEMA_VERSION__1_0_3" (id int);

-- relies on the index the previous diff built after commit
ALTER TABLE orders CLUSTER ON idx_orders_created;
