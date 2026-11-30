-- +goose Up
CREATE TABLE image_catalog (
 ref TEXT PRIMARY KEY,
 bytes INTEGER NOT NULL,
 checked INTEGER NOT NULL
);
