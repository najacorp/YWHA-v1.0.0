-- +goose Up
ALTER TABLE deployments ADD COLUMN runtime TEXT NOT NULL DEFAULT '{}';
