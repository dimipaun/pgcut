-- 1.0.2 -> 1.0.3 clusters on the index the previous diff built after commit
SELECT (SELECT indisvalid AND indisclustered FROM pg_index WHERE indexrelid = 'idx_orders_created'::regclass)
   AND (SELECT array_agg(diff) = ARRAY['1.0.1 -> 1.0.2'] FROM pgcut.after_commit WHERE done_at IS NOT NULL)
