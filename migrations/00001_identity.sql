-- +goose Up
CREATE TABLE owner (
 id INTEGER PRIMARY KEY CHECK(id = 1),
 username TEXT NOT NULL,
 password BLOB NOT NULL,
 salt BLOB NOT NULL,
 language TEXT NOT NULL CHECK(language IN ('pt-BR','en'))
);
CREATE TABLE claim (
 id INTEGER PRIMARY KEY CHECK(id = 1),
 digest BLOB NOT NULL
);
CREATE TABLE sessions (
 digest BLOB PRIMARY KEY,
 expires INTEGER NOT NULL
);
CREATE TABLE audit (
 id INTEGER PRIMARY KEY,
 event TEXT NOT NULL,
 created INTEGER NOT NULL DEFAULT (unixepoch())
);
