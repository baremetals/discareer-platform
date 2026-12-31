CREATE TABLE subscriptions (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL,
    rc_original_transaction_id VARCHAR NOT NULL UNIQUE,
    rc_product_identifier VARCHAR NOT NULL,
    provider VARCHAR(10) NOT NULL,
    purchased_at TIMESTAMP WITHOUT TIME ZONE NOT NULL,
    expires_at TIMESTAMP WITHOUT TIME ZONE,
    cancelled_at TIMESTAMP WITHOUT TIME ZONE,
    is_trial_period BOOLEAN NOT NULL DEFAULT FALSE,
    last_webhook_event_type VARCHAR,
    created_at INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    updated_at INTEGER DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    created_by VARCHAR(50) NOT NULL DEFAULT 'billing-service',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'billing-service'
);
CREATE INDEX idx_subscriptions_user_id ON subscriptions (user_id);
