-- FONS-DD-CORE v0.1: SQLite design DDL, not an executable release migration.
-- Bootstrap fons_ownership only while holding the fixed physical-store lock.
-- General migration/managed writes require the current epoch and commit gate.
PRAGMA foreign_keys = ON;

CREATE TABLE fons_ownership (
  slot INTEGER PRIMARY KEY CHECK (slot = 1),
  app_id TEXT NOT NULL UNIQUE CHECK (length(app_id) BETWEEN 1 AND 255),
  format_version INTEGER NOT NULL CHECK (format_version = 1),
  storage_identity TEXT NOT NULL CHECK (length(storage_identity) = 32 AND storage_identity NOT GLOB '*[^0-9a-f]*'),
  owner_lineage TEXT NOT NULL CHECK (length(owner_lineage) = 32 AND owner_lineage NOT GLOB '*[^0-9a-f]*'),
  owner_term INTEGER NOT NULL CHECK (typeof(owner_term) = 'integer' AND owner_term > 0),
  host_epoch TEXT NOT NULL CHECK (length(host_epoch) BETWEEN 1 AND 128),
  changed_at INTEGER NOT NULL CHECK (typeof(changed_at) = 'integer' AND changed_at >= 0)
);

CREATE TABLE fons_meta (
  slot INTEGER PRIMARY KEY CHECK (slot = 1),
  app_id TEXT NOT NULL UNIQUE REFERENCES fons_ownership(app_id),
  framework_schema INTEGER NOT NULL CHECK (typeof(framework_schema) = 'integer' AND framework_schema > 0),
  created_at INTEGER NOT NULL CHECK (typeof(created_at) = 'integer' AND created_at >= 0)
);

CREATE TABLE module_configs (
  app_id TEXT NOT NULL REFERENCES fons_meta(app_id),
  module_id TEXT NOT NULL CHECK (length(module_id) BETWEEN 1 AND 255),
  contract_version TEXT NOT NULL CHECK (length(contract_version) > 0),
  config_json TEXT NOT NULL CHECK (json_valid(config_json) AND json_type(config_json) = 'object'),
  revision INTEGER NOT NULL CHECK (typeof(revision) = 'integer' AND revision > 0),
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (app_id, module_id)
);

CREATE TABLE module_selections (
  app_id TEXT NOT NULL REFERENCES fons_meta(app_id),
  module_id TEXT NOT NULL CHECK (length(module_id) BETWEEN 1 AND 255),
  desired TEXT NOT NULL CHECK (desired IN ('enabled', 'disabled')),
  release TEXT NOT NULL CHECK (length(release) > 0),
  revision INTEGER NOT NULL CHECK (typeof(revision) = 'integer' AND revision > 0),
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (app_id, module_id)
);

CREATE TABLE module_observations (
  app_id TEXT NOT NULL,
  module_id TEXT NOT NULL,
  host_epoch TEXT NOT NULL CHECK (length(host_epoch) BETWEEN 1 AND 128),
  generation TEXT NOT NULL CHECK (length(generation) BETWEEN 1 AND 128),
  state TEXT NOT NULL CHECK (state IN ('preparing', 'ready', 'draining', 'stopped', 'blocked', 'failed', 'needs-restart')),
  applied_selection_revision INTEGER NOT NULL CHECK (typeof(applied_selection_revision) = 'integer' AND applied_selection_revision >= 0),
  applied_config_revision INTEGER NOT NULL CHECK (typeof(applied_config_revision) = 'integer' AND applied_config_revision >= 0),
  error_code TEXT,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (app_id, module_id),
  FOREIGN KEY (app_id, module_id) REFERENCES module_selections(app_id, module_id)
);

CREATE TABLE extension_bindings (
  app_id TEXT NOT NULL REFERENCES fons_meta(app_id),
  extension_id TEXT NOT NULL CHECK (length(extension_id) BETWEEN 1 AND 255),
  contract_version TEXT NOT NULL CHECK (length(contract_version) > 0),
  provider_id TEXT NOT NULL CHECK (length(provider_id) BETWEEN 1 AND 255),
  revision INTEGER NOT NULL CHECK (typeof(revision) = 'integer' AND revision > 0),
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (app_id, extension_id)
);

CREATE TABLE runtime_operations (
  app_id TEXT NOT NULL REFERENCES fons_meta(app_id),
  operation_id TEXT NOT NULL CHECK (length(operation_id) BETWEEN 1 AND 128),
  kind TEXT NOT NULL CHECK (length(kind) > 0),
  target_id TEXT NOT NULL CHECK (length(target_id) BETWEEN 1 AND 255),
  request_digest TEXT NOT NULL CHECK (length(request_digest) = 64 AND request_digest NOT GLOB '*[^0-9a-f]*'),
  expected_revision INTEGER NOT NULL CHECK (typeof(expected_revision) = 'integer' AND expected_revision >= 0),
  state TEXT NOT NULL CHECK (state IN ('staged', 'running', 'succeeded', 'failed', 'pending-reconcile')),
  step TEXT NOT NULL CHECK (length(step) > 0),
  target_json TEXT NOT NULL CHECK (json_valid(target_json) AND json_type(target_json) = 'object'),
  last_error_code TEXT,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (app_id, operation_id)
);
CREATE INDEX runtime_operations_reconcile ON runtime_operations(app_id, state, created_at);

CREATE TABLE schema_migrations (
  app_id TEXT NOT NULL,
  source_id TEXT NOT NULL CHECK (length(source_id) BETWEEN 1 AND 255),
  owner TEXT NOT NULL CHECK (length(owner) BETWEEN 1 AND 255),
  migration_id TEXT NOT NULL CHECK (length(migration_id) BETWEEN 1 AND 255),
  checksum TEXT NOT NULL CHECK (length(checksum) = 64 AND checksum NOT GLOB '*[^0-9a-f]*'),
  state TEXT NOT NULL CHECK (state IN ('running', 'applied', 'failed')),
  host_epoch TEXT NOT NULL CHECK (length(host_epoch) BETWEEN 1 AND 128),
  started_at INTEGER NOT NULL,
  finished_at INTEGER,
  error_code TEXT,
  PRIMARY KEY (app_id, source_id, owner, migration_id),
  CHECK ((state = 'running' AND finished_at IS NULL) OR (state != 'running' AND finished_at IS NOT NULL))
);

-- The following two tables live in each command's actual transaction domain.
-- They intentionally have no FK to fons_meta, which may be in another source.
CREATE TABLE fons_idempotency_windows (
  app_id TEXT NOT NULL CHECK (length(app_id) BETWEEN 1 AND 255),
  command_id TEXT NOT NULL CHECK (length(command_id) BETWEEN 1 AND 255),
  window_epoch TEXT NOT NULL CHECK (length(window_epoch) = 32 AND window_epoch NOT GLOB '*[^0-9a-f]*'),
  retry_window_ms INTEGER NOT NULL CHECK (typeof(retry_window_ms) = 'integer' AND retry_window_ms > 0),
  retired_before INTEGER NOT NULL CHECK (typeof(retired_before) = 'integer' AND retired_before >= 0),
  PRIMARY KEY (app_id, command_id)
);

CREATE TABLE fons_command_receipts (
  app_id TEXT NOT NULL,
  command_id TEXT NOT NULL,
  idempotency_scope TEXT NOT NULL CHECK (length(idempotency_scope) BETWEEN 1 AND 255),
  operation_id TEXT NOT NULL CHECK (length(operation_id) = 79),
  issued_at INTEGER NOT NULL CHECK (typeof(issued_at) = 'integer' AND issued_at >= 0),
  window_epoch TEXT NOT NULL CHECK (length(window_epoch) = 32 AND window_epoch NOT GLOB '*[^0-9a-f]*'),
  contract_version TEXT NOT NULL CHECK (length(contract_version) > 0),
  request_digest TEXT NOT NULL CHECK (length(request_digest) = 64 AND request_digest NOT GLOB '*[^0-9a-f]*'),
  target_scope_json TEXT NOT NULL CHECK (json_valid(target_scope_json)),
  outcome TEXT NOT NULL CHECK (outcome IN ('succeeded', 'rejected')),
  result_contract TEXT NOT NULL CHECK (length(result_contract) > 0),
  result_json TEXT NOT NULL CHECK (json_valid(result_json)),
  error_code TEXT,
  host_epoch TEXT NOT NULL CHECK (length(host_epoch) BETWEEN 1 AND 128),
  source_generation TEXT NOT NULL CHECK (length(source_generation) BETWEEN 1 AND 128),
  committed_at INTEGER NOT NULL,
  retain_until INTEGER NOT NULL CHECK (retain_until > issued_at),
  PRIMARY KEY (app_id, command_id, idempotency_scope, operation_id),
  FOREIGN KEY (app_id, command_id) REFERENCES fons_idempotency_windows(app_id, command_id),
  CHECK ((outcome = 'succeeded' AND error_code IS NULL) OR (outcome = 'rejected' AND error_code IS NOT NULL))
);
CREATE INDEX command_receipts_retention ON fons_command_receipts(app_id, command_id, issued_at, retain_until);

-- Owned only by the headless example; never a mandatory application model.
CREATE TABLE example_transform_records (
  app_id TEXT NOT NULL,
  record_id TEXT NOT NULL CHECK (length(record_id) BETWEEN 1 AND 255),
  text TEXT NOT NULL CHECK (length(CAST(text AS BLOB)) <= 1024),
  revision INTEGER NOT NULL CHECK (typeof(revision) = 'integer' AND revision > 0),
  last_operation_id TEXT NOT NULL CHECK (length(last_operation_id) = 79),
  PRIMARY KEY (app_id, record_id)
);
