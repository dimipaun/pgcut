DROP TABLE "SCHEMA_VERSION__1_0_0";
CREATE TABLE "SCHEMA_VERSION__1_0_1" (id int);

-- pgcut:after-commit
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_orders_created ON orders (created_at);
