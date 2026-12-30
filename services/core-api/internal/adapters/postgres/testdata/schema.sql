CREATE TABLE users (
    id SERIAL PRIMARY KEY,
    email VARCHAR NOT NULL UNIQUE,
    first_name VARCHAR,
    last_name VARCHAR,
    firebase_id VARCHAR,
    status VARCHAR NOT NULL DEFAULT 'active',
    role VARCHAR DEFAULT 'user',
    has_taken_questionnaire BOOLEAN NOT NULL DEFAULT FALSE,
    has_user_onboarded BOOLEAN DEFAULT FALSE,
    verified_at TIMESTAMP,
    deleted_at TIMESTAMP,
    deleted_by VARCHAR(150),
    accepted_terms BOOLEAN DEFAULT FALSE,
    provider VARCHAR DEFAULT 'system_email_firebase',
    provider_id VARCHAR,
    selected_career_paths JSONB DEFAULT '[]'::jsonb,
    selected_interests JSONB DEFAULT '[]'::jsonb,
    subscription_status VARCHAR NOT NULL DEFAULT 'free',
    stripe_customer_id VARCHAR(255),
    created_at TIMESTAMP NOT NULL DEFAULT (NOW() AT TIME ZONE 'UTC'),
    updated_at TIMESTAMP NOT NULL DEFAULT (NOW() AT TIME ZONE 'UTC')
);
CREATE INDEX idx_users_firebase_id ON users (firebase_id);
CREATE INDEX idx_users_stripe_customer_id ON users (stripe_customer_id);
