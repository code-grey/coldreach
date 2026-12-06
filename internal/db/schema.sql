CREATE TABLE IF NOT EXISTS profiles (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL DEFAULT 'default',
    name TEXT NOT NULL,
    email TEXT NOT NULL DEFAULT '',
    headline TEXT NOT NULL DEFAULT '',
    education_json TEXT NOT NULL DEFAULT '[]',
    companies_json TEXT NOT NULL DEFAULT '[]',
    skills_json TEXT NOT NULL DEFAULT '[]',
    projects_json TEXT NOT NULL DEFAULT '[]',
    interests_json TEXT NOT NULL DEFAULT '[]',
    target_roles_json TEXT NOT NULL DEFAULT '[]',
    raw_text TEXT NOT NULL DEFAULT '',
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS startups (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    domain TEXT NOT NULL UNIQUE,
    website_url TEXT NOT NULL,
    stage TEXT NOT NULL,
    city TEXT NOT NULL,
    sector TEXT NOT NULL,
    stack_json TEXT NOT NULL,
    summary TEXT NOT NULL,
    source_url TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS founders (
    id TEXT PRIMARY KEY,
    startup_id TEXT NOT NULL REFERENCES startups(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    role TEXT NOT NULL,
    linkedin_url TEXT NOT NULL DEFAULT '',
    github_handle TEXT NOT NULL DEFAULT '',
    education TEXT NOT NULL DEFAULT '',
    past_companies_json TEXT NOT NULL DEFAULT '[]',
    hooks_json TEXT NOT NULL DEFAULT '[]',
    email_pattern TEXT NOT NULL DEFAULT '',
    email_confidence TEXT NOT NULL DEFAULT 'mx_unverified',
    mx_provider TEXT NOT NULL DEFAULT '',
    spf_present INTEGER NOT NULL DEFAULT 0,
    dmarc_present INTEGER NOT NULL DEFAULT 0,
    discovered_email TEXT NOT NULL DEFAULT '',
    discovered_source TEXT NOT NULL DEFAULT '',
    verified_at DATETIME,
    confirmed_format TEXT NOT NULL DEFAULT '',
    verify_cache_json TEXT NOT NULL DEFAULT '',
    last_trace_json TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS drafts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL DEFAULT 'default',
    profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    founder_id TEXT NOT NULL REFERENCES founders(id) ON DELETE CASCADE,
    match_score INTEGER NOT NULL,
    match_reasons_json TEXT NOT NULL DEFAULT '[]',
    tone TEXT NOT NULL DEFAULT 'direct_technical',
    subject TEXT NOT NULL,
    body TEXT NOT NULL,
    generation_mode TEXT NOT NULL DEFAULT 'fallback',
    length TEXT NOT NULL DEFAULT 'standard',
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(profile_id, founder_id)
);

CREATE TABLE IF NOT EXISTS outreach (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL DEFAULT 'default',
    draft_id INTEGER NOT NULL REFERENCES drafts(id) ON DELETE CASCADE,
    founder_id TEXT NOT NULL REFERENCES founders(id) ON DELETE CASCADE,
    test_recipient TEXT NOT NULL,
    delivery_mode TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'test_sent',
    sent_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    followup_due_at DATETIME,
    notes TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_founders_startup ON founders(startup_id);
CREATE INDEX IF NOT EXISTS idx_founders_verified_at ON founders(verified_at);
CREATE INDEX IF NOT EXISTS idx_outreach_status ON outreach(status);
