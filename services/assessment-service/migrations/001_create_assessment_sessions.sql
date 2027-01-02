CREATE TABLE IF NOT EXISTS assessment_sessions (
    session_id            VARCHAR(36) PRIMARY KEY,
    user_id               INTEGER NOT NULL,
    firebase_id           VARCHAR(128) NOT NULL,
    status                VARCHAR(32) NOT NULL DEFAULT 'completed'
                              CHECK (status IN ('evaluating', 'completed', 'failed')),
    is_ai_enriched        BOOLEAN NOT NULL DEFAULT FALSE,
    selected_interests    JSONB NOT NULL DEFAULT '[]'::jsonb,
    selected_career_paths JSONB NOT NULL DEFAULT '[]'::jsonb,
    user_answers          JSONB NOT NULL DEFAULT '[]'::jsonb,
    results               JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_assessment_sessions_user_created
    ON assessment_sessions (user_id, created_at DESC, session_id DESC);

CREATE INDEX IF NOT EXISTS idx_assessment_sessions_firebase_created
    ON assessment_sessions (firebase_id, created_at DESC, session_id DESC);
