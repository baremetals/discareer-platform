-- Standalone test schema for assessment-service Tier 2 integration tests.
-- Intentionally omits cross-service foreign keys to users(id) and career_paths(id).

CREATE TABLE IF NOT EXISTS assessment_sessions (
    session_id            VARCHAR(36) PRIMARY KEY,
    user_id               INTEGER NOT NULL,
    firebase_id           VARCHAR(128) NOT NULL,
    status                VARCHAR(32) NOT NULL DEFAULT 'completed'
                              CHECK (status IN ('evaluating', 'completed', 'failed')),
    is_ai_enriched        BOOLEAN NOT NULL DEFAULT FALSE,
    ai_job_id             VARCHAR(64),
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

-- Legacy read-only fallback tables (matching discareer-server/app/modules/assessment/models/*.py)
CREATE TABLE IF NOT EXISTS attributes (
    id               SERIAL PRIMARY KEY,
    name             VARCHAR(255) NOT NULL,
    category         VARCHAR(100),
    description      TEXT,
    created_at       INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    updated_at       INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    created_by       VARCHAR(255),
    last_modified_by VARCHAR(255)
);

CREATE TABLE IF NOT EXISTS questions (
    id               SERIAL PRIMARY KEY,
    text             TEXT NOT NULL,
    source_method    VARCHAR(100),
    attribute_id     INTEGER REFERENCES attributes(id),
    response_mapping JSONB,
    ui_order         INTEGER NOT NULL DEFAULT 1,
    created_at       INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    updated_at       INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    created_by       VARCHAR(255),
    last_modified_by VARCHAR(255)
);

CREATE TABLE IF NOT EXISTS user_responses (
    id                      SERIAL PRIMARY KEY,
    user_id                 INTEGER NOT NULL,
    assessment_session_id   VARCHAR(36) NOT NULL,
    question_id             INTEGER NOT NULL,
    selected_response_score DOUBLE PRECISION NOT NULL,
    selected_response_text  TEXT,
    created_at              INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    updated_at              INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    created_by              VARCHAR(255),
    last_modified_by        VARCHAR(255)
);

CREATE TABLE IF NOT EXISTS user_attribute_scores (
    id                    SERIAL PRIMARY KEY,
    user_id               INTEGER NOT NULL,
    assessment_session_id VARCHAR(36) NOT NULL,
    attribute_id          INTEGER NOT NULL,
    calculated_score      DOUBLE PRECISION NOT NULL,
    created_at            INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    updated_at            INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    created_by            VARCHAR(255),
    last_modified_by      VARCHAR(255)
);

CREATE TABLE IF NOT EXISTS user_career_path_scores (
    id                      SERIAL PRIMARY KEY,
    user_id                 INTEGER NOT NULL,
    assessment_session_id   VARCHAR(36) NOT NULL,
    career_path_id          INTEGER NOT NULL,
    calculated_score        DOUBLE PRECISION NOT NULL,
    is_recommended          BOOLEAN NOT NULL DEFAULT FALSE,
    match_details           JSON,
    critical_thresholds_met BOOLEAN DEFAULT TRUE,
    created_at              INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    updated_at              INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    created_by              VARCHAR(255),
    last_modified_by        VARCHAR(255)
);
