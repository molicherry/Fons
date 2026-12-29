-- Fons data/execution DDL v0.2, 2026-12-23 UTC.
-- F2 module contracts. The Host migrates groups separately after acquiring ownership.
-- Apply only the enabled table groups in their documented transaction domain.
-- IDs/JSON payloads also require contract validation; SQL cannot prove ownership protocols.

PRAGMA foreign_keys = ON;

-- Control-store extension.

CREATE TABLE data_sources (
    app_id TEXT NOT NULL,
    source_id TEXT NOT NULL,
    expected_storage_identity TEXT NOT NULL,
    driver_id TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    connection_ref TEXT NOT NULL,
    namespace TEXT NOT NULL,
    usage TEXT NOT NULL CHECK (usage IN ('control','business','control-business','cache')),
    config_json TEXT NOT NULL CHECK (json_valid(config_json)),
    budget_json TEXT NOT NULL CHECK (json_valid(budget_json)),
    config_revision INTEGER NOT NULL CHECK (config_revision > 0) CHECK (config_revision IS NULL OR typeof(config_revision) = 'integer'),
    enabled INTEGER NOT NULL CHECK (enabled IN (0,1)) CHECK (enabled IS NULL OR typeof(enabled) = 'integer'),
    PRIMARY KEY (app_id, source_id),
    UNIQUE (app_id, expected_storage_identity)
);

CREATE TABLE data_source_bindings (
    app_id TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    binding_id TEXT NOT NULL,
    source_id TEXT NOT NULL,
    required INTEGER NOT NULL CHECK (required IN (0,1)) CHECK (required IS NULL OR typeof(required) = 'integer'),
    required_capabilities_json TEXT NOT NULL CHECK (json_valid(required_capabilities_json)),
    degradation_id TEXT,
    revision INTEGER NOT NULL CHECK (revision > 0) CHECK (revision IS NULL OR typeof(revision) = 'integer'),
    PRIMARY KEY (app_id, owner_id, binding_id),
    FOREIGN KEY (app_id, source_id) REFERENCES data_sources(app_id, source_id),
    CHECK (required = 0 OR degradation_id IS NULL)
);

CREATE TABLE data_source_observations (
    app_id TEXT NOT NULL,
    source_id TEXT NOT NULL,
    generation TEXT NOT NULL,
    host_epoch TEXT NOT NULL,
    applied_config_revision INTEGER NOT NULL CHECK (applied_config_revision > 0) CHECK (applied_config_revision IS NULL OR typeof(applied_config_revision) = 'integer'),
    state TEXT NOT NULL CHECK (state IN ('preparing','ready','draining','stopped','blocked','failed','needs-restart')),
    capabilities_json TEXT NOT NULL CHECK (json_valid(capabilities_json)),
    last_error_code TEXT,
    PRIMARY KEY (app_id, source_id),
    FOREIGN KEY (app_id, source_id) REFERENCES data_sources(app_id, source_id)
);

-- Design only for an additional SQLite store. F2 uses PostgreSQL for additional stores.
-- Additional physical fact store only. A main store reuses fons_ownership instead.
-- Fixed slot prevents per-alias ownership rows; compare full tuple under row lock.

CREATE TABLE source_ownership (
    slot INTEGER NOT NULL PRIMARY KEY CHECK (slot = 1) CHECK (slot IS NULL OR typeof(slot) = 'integer'),
    app_id TEXT NOT NULL UNIQUE,
    storage_identity TEXT NOT NULL UNIQUE,
    owner_lineage TEXT NOT NULL,
    owner_term INTEGER NOT NULL CHECK (owner_term > 0) CHECK (owner_term IS NULL OR typeof(owner_term) = 'integer'),
    host_epoch TEXT NOT NULL,
    changed_at INTEGER NOT NULL,
    format_version INTEGER NOT NULL DEFAULT 1 CHECK (format_version = 1)
);

-- Source transaction domain: events, subscriptions, fanout, retirement.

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

ALTER TABLE event_subscriptions ADD COLUMN acknowledged_sequence BIGINT NOT NULL DEFAULT 0 CHECK (acknowledged_sequence>=0);
CREATE TABLE event_capacity(slot INTEGER PRIMARY KEY CHECK(slot=1),streams INTEGER NOT NULL CHECK(streams BETWEEN 0 AND 256),events INTEGER NOT NULL CHECK(events BETWEEN 0 AND 32768));
INSERT INTO event_capacity VALUES(1,0,0);
CREATE UNIQUE INDEX event_one_retirement ON event_retirements(app_id,source_namespace,stream_id) WHERE state='pending';
CREATE INDEX outbox_history ON outbox_events(app_id,source_namespace,stream_id,stream_sequence,created_at);

-- Consumer effect transaction domain. No cross-database foreign keys.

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

CREATE TABLE consumer_capacity(slot INTEGER PRIMARY KEY CHECK(slot=1),streams INTEGER NOT NULL CHECK(streams BETWEEN 0 AND 256));
INSERT INTO consumer_capacity VALUES(1,0);
CREATE TABLE consumer_retirements(
 app_id TEXT NOT NULL,consumer_id TEXT NOT NULL,source_namespace TEXT NOT NULL,stream_id TEXT NOT NULL,
 operation_id TEXT NOT NULL,old_floor BIGINT NOT NULL,new_floor BIGINT NOT NULL,
 PRIMARY KEY(app_id,consumer_id,source_namespace,operation_id)
);

-- Task effect transaction domain, enabled only with persistent tasks.

CREATE TABLE tasks (
    app_id TEXT NOT NULL,
    task_id TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    task_contract TEXT NOT NULL,
    contract_version TEXT NOT NULL,
    input TEXT NOT NULL CHECK (json_valid(input)),
    input_digest TEXT NOT NULL,
    idempotency_scope TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    initiator_ref TEXT NOT NULL,
    execution_identity_ref TEXT NOT NULL,
    resource_scope TEXT NOT NULL CHECK (json_valid(resource_scope)),
    processor_release TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('queued','retry-wait','blocked','running','succeeded','failed','unknown','cancelled','cancelling')),
    attempt INTEGER NOT NULL DEFAULT 0 CHECK (attempt >= 0) CHECK (attempt IS NULL OR typeof(attempt) = 'integer'),
    next_run_at INTEGER NOT NULL CHECK (next_run_at IS NULL OR typeof(next_run_at) = 'integer'),
    created_at INTEGER NOT NULL CHECK (created_at IS NULL OR typeof(created_at) = 'integer'),
    completed_at INTEGER CHECK (completed_at IS NULL OR typeof(completed_at) = 'integer'),
    last_error_code TEXT,
    PRIMARY KEY (app_id, task_id),
    UNIQUE (app_id, owner_id, task_contract, idempotency_scope, idempotency_key),
    CHECK ((state IN ('succeeded','failed','cancelled') AND completed_at IS NOT NULL) OR (state NOT IN ('succeeded','failed','cancelled') AND completed_at IS NULL))
);

CREATE INDEX tasks_due ON tasks(app_id, state, next_run_at);

CREATE TABLE task_attempts (
    app_id TEXT NOT NULL,
    task_id TEXT NOT NULL,
    attempt INTEGER NOT NULL CHECK (attempt > 0) CHECK (attempt IS NULL OR typeof(attempt) = 'integer'),
    attempt_id TEXT NOT NULL,
    owner_lineage TEXT NOT NULL,
    owner_term INTEGER NOT NULL CHECK (owner_term > 0) CHECK (owner_term IS NULL OR typeof(owner_term) = 'integer'),
    host_epoch TEXT NOT NULL,
    source_generation TEXT NOT NULL,
    processor_release TEXT NOT NULL,
    started_at INTEGER NOT NULL CHECK (started_at IS NULL OR typeof(started_at) = 'integer'),
    finished_at INTEGER CHECK (finished_at IS NULL OR typeof(finished_at) = 'integer'),
    outcome TEXT NOT NULL CHECK (outcome IN ('running','succeeded','failed','retry','unknown','cancelled')),
    checkpoint TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(checkpoint)),
    result_ref TEXT,
    PRIMARY KEY (app_id, task_id, attempt),
    UNIQUE (app_id, attempt_id),
    FOREIGN KEY (app_id, task_id) REFERENCES tasks(app_id, task_id),
    CHECK ((outcome = 'running' AND finished_at IS NULL) OR (outcome <> 'running' AND finished_at IS NOT NULL))
);

CREATE TABLE task_steps (
    app_id TEXT NOT NULL,
    task_id TEXT NOT NULL,
    step_id TEXT NOT NULL,
    contract_version TEXT NOT NULL,
    target_ref TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    request_digest TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('pending','running','succeeded','failed','unknown')),
    target_receipt_ref TEXT,
    last_checked_at INTEGER CHECK (last_checked_at IS NULL OR typeof(last_checked_at) = 'integer'),
    PRIMARY KEY (app_id, task_id, step_id),
    FOREIGN KEY (app_id, task_id) REFERENCES tasks(app_id, task_id)
);

CREATE TABLE task_schedules (
    app_id TEXT NOT NULL,
    schedule_id TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    task_contract TEXT NOT NULL,
    task_template TEXT NOT NULL CHECK (json_valid(task_template)),
    schedule_contract TEXT NOT NULL CHECK (schedule_contract = 'cron/v1'),
    expression TEXT NOT NULL,
    timezone TEXT NOT NULL,
    tzdb_version TEXT NOT NULL,
    misfire_policy TEXT NOT NULL CHECK (misfire_policy IN ('skip','coalesce','bounded-catch-up')),
    catch_up_limit INTEGER NOT NULL CHECK (catch_up_limit > 0) CHECK (catch_up_limit IS NULL OR typeof(catch_up_limit) = 'integer'),
    last_evaluated_at INTEGER NOT NULL CHECK (last_evaluated_at IS NULL OR typeof(last_evaluated_at) = 'integer'),
    next_run_at INTEGER NOT NULL CHECK (next_run_at IS NULL OR typeof(next_run_at) = 'integer'),
    revision INTEGER NOT NULL CHECK (revision > 0) CHECK (revision IS NULL OR typeof(revision) = 'integer'),
    enabled INTEGER NOT NULL CHECK (enabled IN (0,1)) CHECK (enabled IS NULL OR typeof(enabled) = 'integer'),
    PRIMARY KEY (app_id, schedule_id)
);

CREATE TABLE schedule_firings (
    app_id TEXT NOT NULL,
    schedule_id TEXT NOT NULL,
    schedule_revision INTEGER NOT NULL CHECK (schedule_revision > 0) CHECK (schedule_revision IS NULL OR typeof(schedule_revision) = 'integer'),
    scheduled_at_utc INTEGER NOT NULL CHECK (scheduled_at_utc IS NULL OR typeof(scheduled_at_utc) = 'integer'),
    task_id TEXT NOT NULL,
    PRIMARY KEY (app_id, schedule_id, schedule_revision, scheduled_at_utc),
    FOREIGN KEY (app_id, schedule_id) REFERENCES task_schedules(app_id, schedule_id),
    FOREIGN KEY (app_id, task_id) REFERENCES tasks(app_id, task_id),
    UNIQUE (app_id, task_id)
);

ALTER TABLE tasks ADD COLUMN recovery_policy TEXT NOT NULL DEFAULT 'idempotent_retry' CHECK(recovery_policy IN ('idempotent_retry','query_then_decide','manual_unknown'));
ALTER TABLE tasks ADD COLUMN target_ref TEXT NOT NULL DEFAULT '';
ALTER TABLE task_attempts ADD COLUMN deadline BIGINT NOT NULL DEFAULT 0;
CREATE TABLE task_capacity(slot INTEGER PRIMARY KEY CHECK (slot=1), active INTEGER NOT NULL CHECK(active BETWEEN 0 AND 4096), retained INTEGER NOT NULL CHECK(retained BETWEEN 0 AND 32768));
INSERT INTO task_capacity VALUES(1,0,0);
CREATE TABLE task_reconciliations(app_id TEXT NOT NULL, task_id TEXT NOT NULL, attempt INTEGER NOT NULL, evidence TEXT NOT NULL, outcome TEXT NOT NULL, checked_at BIGINT NOT NULL, PRIMARY KEY(app_id,task_id,attempt), FOREIGN KEY(app_id,task_id) REFERENCES tasks(app_id,task_id));
CREATE INDEX attempts_in_progress ON task_attempts(app_id,outcome,deadline);
CREATE INDEX schedules_due ON task_schedules(app_id,enabled,next_run_at);
