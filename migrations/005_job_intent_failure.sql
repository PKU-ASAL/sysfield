ALTER TABLE job_intents ADD COLUMN failed_at timestamptz;
ALTER TABLE job_intents ADD COLUMN error text;
