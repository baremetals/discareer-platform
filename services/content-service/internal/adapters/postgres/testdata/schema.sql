CREATE TYPE bookmark_type AS ENUM ('article', 'recommendation', 'job_role', 'video');

CREATE TABLE industries (
    id SERIAL PRIMARY KEY,
    name VARCHAR NOT NULL UNIQUE,
    description VARCHAR NULL,
    created_at INTEGER NOT NULL DEFAULT 1700000000,
    updated_at INTEGER NULL,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system'
);

CREATE TABLE career_paths (
    id SERIAL PRIMARY KEY,
    name VARCHAR(250) NOT NULL UNIQUE,
    description TEXT NOT NULL,
    category VARCHAR(100) NULL,
    max_possible_profile_score DOUBLE PRECISION NULL,
    created_at INTEGER NOT NULL DEFAULT 1700000000,
    updated_at INTEGER NULL,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system'
);

CREATE TABLE interests (
    id SERIAL PRIMARY KEY,
    category VARCHAR(255) NOT NULL UNIQUE,
    subcategory JSONB NOT NULL,
    created_at INTEGER NOT NULL DEFAULT 1700000000,
    updated_at INTEGER NULL,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system'
);

CREATE TABLE job_roles (
    id SERIAL PRIMARY KEY,
    title VARCHAR(255) NOT NULL,
    description TEXT NOT NULL,
    alias_titles JSONB NULL,
    average_starting_salary VARCHAR NULL,
    average_experienced_salary VARCHAR NULL,
    education_requirements JSONB NULL,
    skills JSONB NULL,
    related_careers JSONB NULL,
    progress_paths TEXT NULL,
    min_score DOUBLE PRECISION NOT NULL DEFAULT 0,
    score_weight DOUBLE PRECISION NOT NULL DEFAULT 1,
    complexity_level VARCHAR(50) NOT NULL,
    shared TEXT NULL,
    career_path_id INTEGER NOT NULL REFERENCES career_paths(id),
    tags JSONB NULL,
    created_at INTEGER NOT NULL DEFAULT 1700000000,
    updated_at INTEGER NULL,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system'
);

CREATE TABLE recommendations (
    id SERIAL PRIMARY KEY,
    title VARCHAR NOT NULL,
    description TEXT NOT NULL,
    type VARCHAR NOT NULL,
    contributor VARCHAR NOT NULL,
    site_name VARCHAR NOT NULL,
    endorsement_count INTEGER NOT NULL DEFAULT 0,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    site_url VARCHAR NULL UNIQUE,
    image_url VARCHAR NULL,
    video_url VARCHAR NULL,
    tags JSONB NULL,
    system_generated BOOLEAN NULL DEFAULT FALSE,
    user_id INTEGER NOT NULL,
    created_at INTEGER NOT NULL DEFAULT 1700000000,
    updated_at INTEGER NULL,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system'
);

CREATE TABLE endorsements (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL,
    recommendation_id INTEGER NOT NULL REFERENCES recommendations(id),
    created_at INTEGER NOT NULL DEFAULT 1700000000,
    updated_at INTEGER NULL,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system',
    CONSTRAINT _user_recommendation_uc UNIQUE (user_id, recommendation_id)
);

CREATE TABLE bookmarks (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL,
    item_id INTEGER NOT NULL,
    item_type bookmark_type NOT NULL,
    article_document_id VARCHAR NULL,
    created_at INTEGER NOT NULL DEFAULT 1700000000,
    updated_at INTEGER NULL,
    created_by VARCHAR(50) NOT NULL DEFAULT 'system',
    last_modified_by VARCHAR(50) NOT NULL DEFAULT 'system',
    CONSTRAINT unique_bookmark UNIQUE (user_id, item_id, item_type)
);
