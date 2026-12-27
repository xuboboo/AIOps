-- A new review proposal starts pending; approval/rejection is a separate decision.
ALTER TABLE unknown_reviews ALTER COLUMN status SET DEFAULT 'pending';
