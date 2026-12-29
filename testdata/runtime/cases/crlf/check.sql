SELECT (SELECT indisvalid FROM pg_index WHERE indexrelid = 'idx_orders_created'::regclass)
   AND (SELECT array_agg(diff) = ARRAY['1.0.0 -> 1.0.1'] FROM pgcut.after_commit WHERE done_at IS NOT NULL)
