CREATE TABLE consumer_offsets (
    app_id TEXT NOT NULL,
    consumer_id TEXT NOT NULL,
    source_namespace TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    ordered BOOLEAN NOT NULL,
    last_sequence BIGINT NOT NULL DEFAULT 0 CHECK (last_sequence >= 0),
    retention_floor BIGINT NOT NULL DEFAULT 1 CHECK (retention_floor > 0),
    revision BIGINT NOT NULL CHECK (revision > 0),
    PRIMARY KEY (app_id, consumer_id, source_namespace, stream_id),
    CHECK (retention_floor - 1 <= last_sequence)
);

CREATE TABLE inbox_receipts (
    app_id TEXT NOT NULL,
    source_namespace TEXT NOT NULL,
    event_id TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    stream_sequence BIGINT NOT NULL CHECK (stream_sequence > 0),
    consumer_id TEXT NOT NULL,
    event_contract TEXT NOT NULL,
    payload_digest TEXT NOT NULL,
    received_at BIGINT NOT NULL,
    result_ref TEXT,
    PRIMARY KEY (app_id, source_namespace, event_id, consumer_id),
    UNIQUE (app_id, consumer_id, source_namespace, stream_id, stream_sequence),
    FOREIGN KEY (app_id, consumer_id, source_namespace, stream_id) REFERENCES consumer_offsets(app_id, consumer_id, source_namespace, stream_id)
);
