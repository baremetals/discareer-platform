CREATE TYPE cv_source_type AS ENUM ('PROFILE', 'UPLOAD');

CREATE TABLE users (
    id SERIAL PRIMARY KEY,
    email VARCHAR NOT NULL UNIQUE,
    first_name VARCHAR,
    last_name VARCHAR,
    firebase_id VARCHAR,
    fcm_token VARCHAR,
    avatar VARCHAR,
    bio TEXT,
    status VARCHAR NOT NULL DEFAULT 'active',
    role VARCHAR DEFAULT 'user',
    has_taken_questionnaire BOOLEAN NOT NULL DEFAULT FALSE,
    has_user_onboarded BOOLEAN DEFAULT FALSE,
    verified_at TIMESTAMP,
    disabled_reason VARCHAR,
    locked_out_reason VARCHAR,
    banned_reason VARCHAR,
    deleted_at TIMESTAMP,
    deleted_by VARCHAR(150),
    accepted_terms BOOLEAN DEFAULT FALSE,
    is_anonymous BOOLEAN DEFAULT FALSE,
    provider VARCHAR DEFAULT 'system_email_firebase',
    provider_id VARCHAR,
    user_ai_name VARCHAR,
    selected_career_paths JSONB DEFAULT '[]'::jsonb,
    selected_interests JSONB DEFAULT '[]'::jsonb,
    user_metadata JSONB DEFAULT '{}'::jsonb,
    subscription_status VARCHAR(9) NOT NULL DEFAULT 'free',
    stripe_customer_id VARCHAR(255),
    created_at INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    updated_at INTEGER DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system'
);
CREATE INDEX idx_users_firebase_id ON users (firebase_id);
CREATE INDEX idx_users_stripe_customer_id ON users (stripe_customer_id);

CREATE TABLE user_devices (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id VARCHAR NOT NULL,
    device_name VARCHAR,
    device_type VARCHAR,
    device_model VARCHAR,
    device_os_version VARCHAR,
    app_version VARCHAR,
    fcm_token VARCHAR,
    is_active BOOLEAN DEFAULT TRUE,
    last_active_at INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    settings JSONB DEFAULT '{}'::jsonb,
    notification_preferences JSONB DEFAULT '{}'::jsonb,
    created_at INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    updated_at INTEGER DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system'
);
CREATE INDEX idx_user_devices_user_id ON user_devices (user_id);

CREATE TABLE user_profiles (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    email VARCHAR,
    full_name VARCHAR(255),
    phone_number VARCHAR(50),
    linkedin_url VARCHAR(255),
    professional_url VARCHAR(255),
    professional_summary TEXT,
    skills JSONB DEFAULT '[]'::jsonb,
    location VARCHAR(255),
    career_stage VARCHAR(50) DEFAULT 'working_professional',
    work_authorization VARCHAR(50) DEFAULT 'uk_citizen_settled',
    target_graduation_year INTEGER,
    degree_subject VARCHAR(255),
    created_at INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    updated_at INTEGER DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system'
);

CREATE TABLE work_experiences (
    id SERIAL PRIMARY KEY,
    profile_id INTEGER NOT NULL REFERENCES user_profiles(id) ON DELETE CASCADE,
    company_name VARCHAR(255) NOT NULL,
    job_title VARCHAR(255) NOT NULL,
    start_date VARCHAR(50),
    end_date VARCHAR(50),
    employment_type VARCHAR(50) DEFAULT 'Full-time',
    location VARCHAR(255),
    location_type VARCHAR(50) DEFAULT 'Hybrid',
    is_current_role BOOLEAN DEFAULT FALSE,
    achievements TEXT,
    created_at INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    updated_at INTEGER DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system'
);
CREATE INDEX idx_work_experiences_profile_id ON work_experiences (profile_id);

CREATE TABLE education_history (
    id SERIAL PRIMARY KEY,
    profile_id INTEGER NOT NULL REFERENCES user_profiles(id) ON DELETE CASCADE,
    institution_name VARCHAR(255) NOT NULL,
    degree VARCHAR(255) NOT NULL,
    field_of_study VARCHAR(255),
    start_date VARCHAR(50),
    end_date VARCHAR(50),
    location VARCHAR(255),
    is_currently_studying BOOLEAN DEFAULT FALSE,
    grade VARCHAR(125) NOT NULL DEFAULT '',
    description TEXT,
    created_at INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    updated_at INTEGER DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system'
);
CREATE INDEX idx_education_history_profile_id ON education_history (profile_id);

CREATE TABLE cv_versions (
    id SERIAL PRIMARY KEY,
    profile_id INTEGER NOT NULL REFERENCES user_profiles(id) ON DELETE CASCADE,
    shareable_link_id UUID NOT NULL UNIQUE,
    version_name VARCHAR(255) NOT NULL,
    full_name VARCHAR(255),
    email VARCHAR(255),
    phone_number VARCHAR(50),
    linkedin_url VARCHAR(255),
    professional_url VARCHAR(255),
    location VARCHAR(255),
    professional_summary TEXT,
    skills JSONB DEFAULT '[]'::jsonb,
    work_experiences JSONB DEFAULT '[]'::jsonb,
    education_history JSONB DEFAULT '[]'::jsonb,
    custom_sections JSONB DEFAULT '[]'::jsonb,
    editor_content TEXT,
    source_type cv_source_type NOT NULL DEFAULT 'PROFILE',
    file_url VARCHAR(1024),
    file_path VARCHAR(1024),
    created_at INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    updated_at INTEGER DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system'
);
CREATE INDEX idx_cv_versions_profile_id ON cv_versions (profile_id);
