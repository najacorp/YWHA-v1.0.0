-- +goose Up
ALTER TABLE deployments ADD COLUMN artifact_id TEXT NOT NULL DEFAULT '';
ALTER TABLE deployments ADD COLUMN previous_id TEXT REFERENCES deployments(id);
ALTER TABLE deployments ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE deployments ADD COLUMN lease_until INTEGER;
ALTER TABLE deployments ADD COLUMN cancel_requested INTEGER NOT NULL DEFAULT 0;
ALTER TABLE deployments ADD COLUMN operation TEXT NOT NULL DEFAULT 'publish';
UPDATE deployments SET artifact_id=id;
CREATE INDEX events_history ON events(deployment,id);
