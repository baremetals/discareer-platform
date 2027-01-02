ALTER TABLE assessment_sessions
    ADD COLUMN IF NOT EXISTS ai_job_id VARCHAR(64);
