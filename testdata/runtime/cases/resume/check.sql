SELECT (SELECT indisvalid FROM pg_index WHERE indexrelid = 'idx_orders_created'::regclass)
   AND to_regclass('idx_only_in_stored_text') IS NOT NULL
   AND NOT EXISTS (SELECT 1 FROM pgcut.after_commit WHERE done_at IS NULL)
