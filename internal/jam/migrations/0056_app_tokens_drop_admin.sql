-- App tokens never reach the admin API (COV-1246): drop the flag 0025 added.
ALTER TABLE app_tokens DROP COLUMN admin;
