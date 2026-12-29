CREATE TABLE consumer_offsets (
    app_id TEXT NOT NULL,
    consumer_id TEXT NOT NULL,
    source_namespace TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    ordered INTEGER NOT NULL CHECK (ordered IN (0,1)) CHECK (ordered IS NULL OR typeof(ordered) = 'integer'),
    last_sequence INTEGER NOT NULL DEFAULT 0 CHECK (last_sequence >= 0) CHECK (last_sequence IS NULL OR typeof(last_sequence) = 'integer'),
    retention_floor INTEGER NOT NULL DEFAULT 1 CHECK (retention_floor > 0) CHECK (retention_floor IS NULL OR typeof(retention_floor) = 'integer'),
    revision INTEGER NOT NULL CHECK (revision > 0) CHECK (revision IS NULL OR typeof(revision) = 'integer'),
    PRIMARY KEY (app_id, consumer_id, source_namespace, stream_id),
    CHECK (retention_floor - 1 <= last_sequence)
);

CREATE TABLE inbox_receipts (
    app_id TEXT NOT NULL,
    source_namespace TEXT NOT NULL,
    event_id TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    stream_sequence INTEGER NOT NULL CHECK (stream_sequence > 0) CHECK (stream_sequence IS NULL OR typeof(stream_sequence) = 'integer'),
    consumer_id TEXT NOT NULL,
    event_contract TEXT NOT NULL,
    payload_digest TEXT NOT NULL,
    received_at INTEGER NOT NULL CHECK (received_at IS NULL OR typeof(received_at) = 'integer'),
    result_ref TEXT,
    PRIMARY KEY (app_id, source_namespace, event_id, consumer_id),
    UNIQUE (app_id, consumer_id, source_namespace, stream_id, stream_sequence),
    FOREIGN KEY (app_id, consumer_id, source_namespace, stream_id) REFERENCES consumer_offsets(app_id, consumer_id, source_namespace, stream_id)
);
