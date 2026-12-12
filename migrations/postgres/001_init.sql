-- PostgreSQL 16 + TimescaleDB production schema for Nodos Control Plane
CREATE EXTENSION IF NOT EXISTS timescaledb;

CREATE TABLE IF NOT EXISTS users (
    id UUID PRIMARY KEY,
    email TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS vps_nodes (
    id TEXT PRIMARY KEY,
    name TEXT UNIQUE NOT NULL,
    hostname TEXT NOT NULL DEFAULT '',
    agent_version TEXT NOT NULL DEFAULT '',
    spec_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    agent_token_hash TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    docker_status TEXT NOT NULL DEFAULT 'unknown',
    systemd_status TEXT NOT NULL DEFAULT 'unknown',
    latest_metrics_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    processes_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    systemd_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    cron_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    last_seen_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS node_metrics (
    time TIMESTAMPTZ NOT NULL,
    node_id TEXT NOT NULL REFERENCES vps_nodes(id) ON DELETE CASCADE,
    cpu_pct DOUBLE PRECISION NOT NULL,
    mem_used_bytes BIGINT NOT NULL,
    mem_total_bytes BIGINT NOT NULL,
    disk_used_pct DOUBLE PRECISION NOT NULL,
    net_rx_bps DOUBLE PRECISION NOT NULL,
    net_tx_bps DOUBLE PRECISION NOT NULL,
    load_1m DOUBLE PRECISION NOT NULL
);
SELECT create_hypertable('node_metrics', 'time', if_not_exists => TRUE);
SELECT add_retention_policy('node_metrics', INTERVAL '7 days', if_not_exists => TRUE);

CREATE TABLE IF NOT EXISTS projects (
    id TEXT PRIMARY KEY,
    slug TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    owner TEXT NOT NULL,
    repo_url TEXT NOT NULL DEFAULT '',
    branch TEXT NOT NULL DEFAULT 'main',
    active_commit TEXT NOT NULL DEFAULT '',
    environment TEXT NOT NULL DEFAULT 'production',
    node_ids_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    containers_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    systemd_units_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    compose_path TEXT NOT NULL DEFAULT '',
    manifest_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    ingest_key_hash TEXT NOT NULL,
    ingest_key_prefix TEXT NOT NULL,
    compliance_status TEXT NOT NULL DEFAULT 'Stale',
    last_heartbeat_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS api_metrics (
    time TIMESTAMPTZ NOT NULL,
    project_id TEXT NOT NULL,
    environment TEXT NOT NULL,
    route TEXT NOT NULL,
    method TEXT NOT NULL,
    req_count BIGINT NOT NULL,
    err_4xx BIGINT NOT NULL,
    err_5xx BIGINT NOT NULL,
    p50_ms DOUBLE PRECISION NOT NULL,
    p95_ms DOUBLE PRECISION NOT NULL,
    p99_ms DOUBLE PRECISION NOT NULL
);
SELECT create_hypertable('api_metrics', 'time', if_not_exists => TRUE);
SELECT add_retention_policy('api_metrics', INTERVAL '14 days', if_not_exists => TRUE);

CREATE TABLE IF NOT EXISTS secrets (
    id UUID PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    environment TEXT NOT NULL,
    key_name TEXT NOT NULL,
    encrypted_value TEXT NOT NULL,
    version INT NOT NULL DEFAULT 1,
    updated_by TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(project_id, environment, key_name)
);

CREATE TABLE IF NOT EXISTS audit_logs (
    id UUID PRIMARY KEY,
    user_id TEXT NOT NULL,
    user_email TEXT NOT NULL,
    ip_addr TEXT NOT NULL,
    action TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    details TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_created ON audit_logs(created_at DESC);
