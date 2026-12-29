SELECT (SELECT indisvalid FROM pg_index WHERE indexrelid = 'idx_orders_created'::regclass)
   AND NOT EXISTS (SELECT 1 FROM pgcut.after_commit WHERE done_at IS NULL)
