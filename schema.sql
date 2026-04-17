CREATE TABLE IF NOT EXISTS trends (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    type TEXT NOT NULL DEFAULT 'hashtag',
    category TEXT NOT NULL DEFAULT '[]',
    region TEXT NOT NULL DEFAULT 'global',
    first_seen DATETIME NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS signal_data_points (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    trend_id TEXT NOT NULL,
    timestamp DATETIME NOT NULL,
    usage_count INTEGER NOT NULL DEFAULT 0,
    unique_creators INTEGER NOT NULL DEFAULT 0,
    avg_views INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (trend_id) REFERENCES trends(id) ON DELETE CASCADE,
    UNIQUE(trend_id, timestamp)
);

CREATE INDEX IF NOT EXISTS idx_signals_trend_id ON signal_data_points(trend_id);
CREATE INDEX IF NOT EXISTS idx_signals_timestamp ON signal_data_points(timestamp);

CREATE TABLE IF NOT EXISTS trend_analysis_results (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    trend_id TEXT NOT NULL UNIQUE,
    lifecycle_stage TEXT NOT NULL,
    burst_score REAL NOT NULL DEFAULT 0,
    growth_rate REAL NOT NULL DEFAULT 0,
    creator_diversity_score REAL NOT NULL DEFAULT 0,
    velocity_score REAL NOT NULL DEFAULT 0,
    analyzed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (trend_id) REFERENCES trends(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_analysis_stage_score ON trend_analysis_results(lifecycle_stage, burst_score DESC);
