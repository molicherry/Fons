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
