-- V1.1 D-05: a freshly seeded administrator must replace the published
-- initial password before using the rest of the platform.
ALTER TABLE users ADD COLUMN must_change_password boolean NOT NULL DEFAULT false;
