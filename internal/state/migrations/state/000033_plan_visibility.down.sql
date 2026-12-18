-- Older versions would expose hidden priced templates. Refuse that downgrade
-- until an operator has explicitly made every template public.
CREATE TEMP TABLE IF NOT EXISTS plan_visibility_downgrade_guard (ok INTEGER CHECK(ok = 1));
INSERT INTO plan_visibility_downgrade_guard SELECT CASE WHEN EXISTS(SELECT 1 FROM plans WHERE is_hidden = 1) THEN 0 ELSE 1 END;
DROP TABLE plan_visibility_downgrade_guard;
ALTER TABLE deposit_intents DROP COLUMN rate_valid_until_ns;
ALTER TABLE deposit_intents DROP COLUMN rate_observed_at_ns;
ALTER TABLE plans DROP COLUMN is_hidden;
