-- +goose Up
CREATE TABLE settings (
 name TEXT PRIMARY KEY,
 value TEXT NOT NULL
);
CREATE TABLE domain_checks (
 project TEXT PRIMARY KEY REFERENCES projects(id),
 requested INTEGER NOT NULL DEFAULT 1,
 payload TEXT NOT NULL DEFAULT '{}',
 observed INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE engine_stats (
 container TEXT PRIMARY KEY,
 cpu TEXT NOT NULL,
 memory TEXT NOT NULL,
 stamp INTEGER NOT NULL
);
