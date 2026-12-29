create table "SCHEMA_VERSION__1_0_2" (id int);

CREATE TABLE orders (
    id bigint PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    note text
);

CREATE INDEX idx_orders_created ON orders (created_at);

-- The stored text has one more index than the diff file: a runtime must run the stored text.
-- As if the process died while the concurrent build ran: the index is INVALID and the part is pending.
UPDATE pg_index SET indisvalid = false WHERE indexrelid = 'idx_orders_created'::regclass;
CREATE SCHEMA pgcut;
CREATE TABLE pgcut.after_commit (
    diff text PRIMARY KEY,
    statements text NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT now(),
    done_at timestamptz
);
INSERT INTO pgcut.after_commit (diff, statements) VALUES ('1.0.1 -> 1.0.2',
    'CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_orders_created ON orders (created_at);
     CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_only_in_stored_text ON orders (note);');
