CREATE TABLE event_streams (
    app_id TEXT NOT NULL,
    source_namespace TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    last_sequence INTEGER NOT NULL DEFAULT 0 CHECK (last_sequence >= 0) CHECK (last_sequence IS NULL OR typeof(last_sequence) = 'integer'),
    retention_floor INTEGER NOT NULL DEFAULT 1 CHECK (retention_floor > 0) CHECK (retention_floor IS NULL OR typeof(retention_floor) = 'integer'),
    PRIMARY KEY (app_id, source_namespace, stream_id),
    CHECK (retention_floor - 1 <= last_sequence)
);

CREATE TABLE event_subscriptions (
    app_id TEXT NOT NULL,
    source_namespace TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    consumer_id TEXT NOT NULL,
    start_sequence INTEGER NOT NULL CHECK (start_sequence > 0) CHECK (start_sequence IS NULL OR typeof(start_sequence) = 'integer'),
    end_sequence INTEGER CHECK (end_sequence IS NULL OR typeof(end_sequence) = 'integer'),
    state TEXT NOT NULL CHECK (state IN ('active','draining','retired')),
    revision INTEGER NOT NULL CHECK (revision > 0) CHECK (revision IS NULL OR typeof(revision) = 'integer'),
    PRIMARY KEY (app_id, source_namespace, stream_id, consumer_id),
    FOREIGN KEY (app_id, source_namespace, stream_id) REFERENCES event_streams(app_id, source_namespace, stream_id),
    CHECK (end_sequence IS NULL OR end_sequence >= start_sequence - 1),
    CHECK ((state = 'active' AND end_sequence IS NULL) OR (state <> 'active' AND end_sequence IS NOT NULL))
);

CREATE TABLE outbox_events (
    app_id TEXT NOT NULL,
    source_namespace TEXT NOT NULL,
    event_id TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    stream_sequence INTEGER NOT NULL CHECK (stream_sequence > 0) CHECK (stream_sequence IS NULL OR typeof(stream_sequence) = 'integer'),
    event_contract TEXT NOT NULL,
    contract_version TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    aggregate_key TEXT,
    aggregate_revision INTEGER CHECK (aggregate_revision IS NULL OR typeof(aggregate_revision) = 'integer'),
    payload TEXT NOT NULL CHECK (json_valid(payload)),
    payload_digest TEXT NOT NULL,
    created_at INTEGER NOT NULL CHECK (created_at IS NULL OR typeof(created_at) = 'integer'),
    PRIMARY KEY (app_id, source_namespace, event_id),
    UNIQUE (app_id, source_namespace, stream_id, stream_sequence),
    FOREIGN KEY (app_id, source_namespace, stream_id) REFERENCES event_streams(app_id, source_namespace, stream_id),
    CHECK ((aggregate_key IS NULL AND aggregate_revision IS NULL) OR (aggregate_key IS NOT NULL AND aggregate_revision IS NOT NULL AND aggregate_revision > 0))
);

CREATE TABLE outbox_deliveries (
    app_id TEXT NOT NULL,
    source_namespace TEXT NOT NULL,
    event_id TEXT NOT NULL,
    consumer_id TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('pending','dispatching','acknowledged','failed')),
    attempt INTEGER NOT NULL DEFAULT 0 CHECK (attempt >= 0) CHECK (attempt IS NULL OR typeof(attempt) = 'integer'),
    claim_id TEXT,
    claim_lineage TEXT,
    claim_term INTEGER CHECK (claim_term IS NULL OR typeof(claim_term) = 'integer'),
    claim_epoch TEXT,
    claimed_at INTEGER CHECK (claimed_at IS NULL OR typeof(claimed_at) = 'integer'),
    claim_deadline INTEGER CHECK (claim_deadline IS NULL OR typeof(claim_deadline) = 'integer'),
    next_attempt_at INTEGER NOT NULL CHECK (next_attempt_at IS NULL OR typeof(next_attempt_at) = 'integer'),
    last_error_code TEXT,
    acknowledged_at INTEGER CHECK (acknowledged_at IS NULL OR typeof(acknowledged_at) = 'integer'),
    PRIMARY KEY (app_id, source_namespace, event_id, consumer_id),
    FOREIGN KEY (app_id, source_namespace, event_id) REFERENCES outbox_events(app_id, source_namespace, event_id),
    CHECK ((claim_id IS NULL AND claim_lineage IS NULL AND claim_term IS NULL AND claim_epoch IS NULL AND claimed_at IS NULL AND claim_deadline IS NULL) OR (claim_id IS NOT NULL AND claim_lineage IS NOT NULL AND claim_term IS NOT NULL AND claim_term > 0 AND claim_epoch IS NOT NULL AND claimed_at IS NOT NULL AND claim_deadline IS NOT NULL AND claim_deadline > claimed_at)),
    CHECK (state <> 'dispatching' OR (claim_id IS NOT NULL AND attempt > 0)),
    CHECK ((state = 'acknowledged' AND acknowledged_at IS NOT NULL) OR (state <> 'acknowledged' AND acknowledged_at IS NULL))
);

CREATE INDEX outbox_dispatch_due ON outbox_deliveries(app_id, state, next_attempt_at);

CREATE TABLE event_retirements (
    app_id TEXT NOT NULL,
    operation_id TEXT NOT NULL,
    source_namespace TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    old_floor INTEGER NOT NULL CHECK (old_floor > 0) CHECK (old_floor IS NULL OR typeof(old_floor) = 'integer'),
    new_floor INTEGER NOT NULL CHECK (new_floor > old_floor) CHECK (new_floor IS NULL OR typeof(new_floor) = 'integer'),
    required_consumers TEXT NOT NULL CHECK (json_valid(required_consumers)),
    state TEXT NOT NULL CHECK (state IN ('pending','confirmed')),
    PRIMARY KEY (app_id, operation_id),
    FOREIGN KEY (app_id, source_namespace, stream_id) REFERENCES event_streams(app_id, source_namespace, stream_id)
);

CREATE TABLE event_retirement_acks (
    app_id TEXT NOT NULL,
    operation_id TEXT NOT NULL,
    consumer_id TEXT NOT NULL,
    confirmed_floor INTEGER NOT NULL CHECK (confirmed_floor > 0) CHECK (confirmed_floor IS NULL OR typeof(confirmed_floor) = 'integer'),
    confirmed_at INTEGER NOT NULL CHECK (confirmed_at IS NULL OR typeof(confirmed_at) = 'integer'),
    PRIMARY KEY (app_id, operation_id, consumer_id),
    FOREIGN KEY (app_id, operation_id) REFERENCES event_retirements(app_id, operation_id)
);
