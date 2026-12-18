PRAGMA foreign_keys = ON;
CREATE TABLE IF NOT EXISTS messages (
 seq INTEGER PRIMARY KEY,
 id TEXT NOT NULL UNIQUE CHECK(length(id)>0),
 created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
 seen_at TEXT,
 snapshot TEXT NOT NULL,
 raw BLOB NOT NULL,
 search TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS attachments (
 id TEXT PRIMARY KEY NOT NULL DEFAULT (lower(hex(randomblob(16)))),
 message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
 filename TEXT NOT NULL,
 mime_type TEXT NOT NULL,
 cid TEXT NOT NULL,
 data BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS by_message ON attachments(message_id);
