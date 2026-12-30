CREATE TABLE subscriptions (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL,
    rc_original_transaction_id VARCHAR NOT NULL UNIQUE,
    rc_product_identifier VARCHAR NOT NULL,
    provider VARCHAR NOT NULL,
    purchased_at TIMESTAMP NOT NULL DEFAULT (NOW() AT TIME ZONE 'UTC'),
    expires_at TIMESTAMP,
    cancelled_at TIMESTAMP,
    is_trial_period BOOLEAN NOT NULL DEFAULT FALSE,
    last_webhook_event_type VARCHAR,
    created_at TIMESTAMP NOT NULL DEFAULT (NOW() AT TIME ZONE 'UTC'),
    updated_at TIMESTAMP NOT NULL DEFAULT (NOW() AT TIME ZONE 'UTC')
);
CREATE INDEX idx_subscriptions_user_id ON subscriptions (user_id);
