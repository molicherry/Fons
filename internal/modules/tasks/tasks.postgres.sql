CREATE TABLE tasks (
    app_id TEXT NOT NULL,
    task_id TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    task_contract TEXT NOT NULL,
    contract_version TEXT NOT NULL,
    input JSONB NOT NULL,
    input_digest TEXT NOT NULL,
    idempotency_scope TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    initiator_ref TEXT NOT NULL,
    execution_identity_ref TEXT NOT NULL,
    resource_scope JSONB NOT NULL,
    processor_release TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('queued','retry-wait','blocked','running','succeeded','failed','unknown','cancelled','cancelling')),
    attempt BIGINT NOT NULL DEFAULT 0 CHECK (attempt >= 0),
    next_run_at BIGINT NOT NULL,
    created_at BIGINT NOT NULL,
    completed_at BIGINT,
    last_error_code TEXT,
    PRIMARY KEY (app_id, task_id),
    UNIQUE (app_id, owner_id, task_contract, idempotency_scope, idempotency_key),
    CHECK ((state IN ('succeeded','failed','cancelled') AND completed_at IS NOT NULL) OR (state NOT IN ('succeeded','failed','cancelled') AND completed_at IS NULL))
);

CREATE INDEX tasks_due ON tasks(app_id, state, next_run_at);

CREATE TABLE task_attempts (
    app_id TEXT NOT NULL,
    task_id TEXT NOT NULL,
    attempt BIGINT NOT NULL CHECK (attempt > 0),
    attempt_id TEXT NOT NULL,
    owner_lineage TEXT NOT NULL,
    owner_term BIGINT NOT NULL CHECK (owner_term > 0),
    host_epoch TEXT NOT NULL,
    source_generation TEXT NOT NULL,
    processor_release TEXT NOT NULL,
    started_at BIGINT NOT NULL,
    finished_at BIGINT,
    outcome TEXT NOT NULL CHECK (outcome IN ('running','succeeded','failed','retry','unknown','cancelled')),
    checkpoint JSONB NOT NULL DEFAULT '{}',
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
    last_checked_at BIGINT,
    PRIMARY KEY (app_id, task_id, step_id),
    FOREIGN KEY (app_id, task_id) REFERENCES tasks(app_id, task_id)
);

CREATE TABLE task_schedules (
    app_id TEXT NOT NULL,
    schedule_id TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    task_contract TEXT NOT NULL,
    task_template JSONB NOT NULL,
    schedule_contract TEXT NOT NULL CHECK (schedule_contract = 'cron/v1'),
    expression TEXT NOT NULL,
    timezone TEXT NOT NULL,
    tzdb_version TEXT NOT NULL,
    misfire_policy TEXT NOT NULL CHECK (misfire_policy IN ('skip','coalesce','bounded-catch-up')),
    catch_up_limit BIGINT NOT NULL CHECK (catch_up_limit > 0),
    last_evaluated_at BIGINT NOT NULL,
    next_run_at BIGINT NOT NULL,
    revision BIGINT NOT NULL CHECK (revision > 0),
    enabled BOOLEAN NOT NULL,
    PRIMARY KEY (app_id, schedule_id)
);

CREATE TABLE schedule_firings (
    app_id TEXT NOT NULL,
    schedule_id TEXT NOT NULL,
    schedule_revision BIGINT NOT NULL CHECK (schedule_revision > 0),
    scheduled_at_utc BIGINT NOT NULL,
    task_id TEXT NOT NULL,
    PRIMARY KEY (app_id, schedule_id, schedule_revision, scheduled_at_utc),
    FOREIGN KEY (app_id, schedule_id) REFERENCES task_schedules(app_id, schedule_id),
    FOREIGN KEY (app_id, task_id) REFERENCES tasks(app_id, task_id),
    UNIQUE (app_id, task_id)
);
