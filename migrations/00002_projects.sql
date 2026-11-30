-- +goose Up
CREATE TABLE sources (
 id TEXT PRIMARY KEY,
 kind TEXT NOT NULL CHECK(kind IN ('zip','folder')),
 name TEXT NOT NULL,
 created INTEGER NOT NULL DEFAULT (unixepoch()),
 report TEXT NOT NULL
);
CREATE TABLE projects (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 hostname TEXT NOT NULL UNIQUE,
 active TEXT REFERENCES deployments(id),
 created INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE TABLE deployments (
 id TEXT PRIMARY KEY,
 project TEXT NOT NULL REFERENCES projects(id),
 source TEXT NOT NULL REFERENCES sources(id),
 profile TEXT NOT NULL,
 public_root TEXT NOT NULL,
 spa INTEGER NOT NULL CHECK(spa IN (0,1)),
 state TEXT NOT NULL CHECK(state IN ('queued','preparing','health_check','switching','live','failed','interrupted','canceled','superseded')),
 diagnostic TEXT NOT NULL DEFAULT '',
 created INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE UNIQUE INDEX deployment_inflight ON deployments(project)
 WHERE state IN ('queued','preparing','health_check','switching','interrupted');
CREATE TABLE events (
 id INTEGER PRIMARY KEY,
 deployment TEXT NOT NULL REFERENCES deployments(id),
 state TEXT NOT NULL,
 created INTEGER NOT NULL DEFAULT (unixepoch())
);
