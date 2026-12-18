-- Visibility is independent of availability and the agreed renewal price.
-- Existing templates remain public unless an operator explicitly hides them.
ALTER TABLE plans ADD COLUMN is_hidden INTEGER NOT NULL DEFAULT 0 CHECK(is_hidden IN (0, 1));
ALTER TABLE deposit_intents ADD COLUMN rate_observed_at_ns INTEGER NOT NULL DEFAULT 0;
ALTER TABLE deposit_intents ADD COLUMN rate_valid_until_ns INTEGER NOT NULL DEFAULT 0;
