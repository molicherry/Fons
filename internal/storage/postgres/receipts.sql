CREATE TABLE fons_idempotency_windows (
  app_id TEXT NOT NULL CHECK (length(app_id) BETWEEN 1 AND 255),
  command_id TEXT NOT NULL CHECK (length(command_id) BETWEEN 1 AND 255),
  window_epoch TEXT NOT NULL CHECK (length(window_epoch) = 32 AND window_epoch ~ '^[0-9a-f]+$'),
  retry_window_ms BIGINT NOT NULL CHECK (retry_window_ms > 0),
  retired_before BIGINT NOT NULL CHECK (retired_before >= 0),
  PRIMARY KEY (app_id, command_id)
);

CREATE TABLE fons_command_receipts (
  app_id TEXT NOT NULL,
  command_id TEXT NOT NULL,
  idempotency_scope TEXT NOT NULL CHECK (length(idempotency_scope) BETWEEN 1 AND 255),
  operation_id TEXT NOT NULL CHECK (length(operation_id) = 79),
  issued_at BIGINT NOT NULL CHECK (issued_at >= 0),
  window_epoch TEXT NOT NULL CHECK (length(window_epoch) = 32 AND window_epoch ~ '^[0-9a-f]+$'),
  contract_version TEXT NOT NULL CHECK (length(contract_version) > 0),
  request_digest TEXT NOT NULL CHECK (length(request_digest) = 64 AND request_digest ~ '^[0-9a-f]+$'),
  target_scope_json TEXT NOT NULL CHECK (target_scope_json IS JSON),
  outcome TEXT NOT NULL CHECK (outcome IN ('succeeded', 'rejected')),
  result_contract TEXT NOT NULL CHECK (length(result_contract) > 0),
  result_json TEXT NOT NULL CHECK (result_json IS JSON),
  error_code TEXT,
  host_epoch TEXT NOT NULL CHECK (length(host_epoch) BETWEEN 1 AND 128),
  source_generation TEXT NOT NULL CHECK (length(source_generation) BETWEEN 1 AND 128),
  committed_at BIGINT NOT NULL,
  retain_until BIGINT NOT NULL CHECK (retain_until > issued_at),
  PRIMARY KEY (app_id, command_id, idempotency_scope, operation_id),
  FOREIGN KEY (app_id, command_id) REFERENCES fons_idempotency_windows(app_id, command_id),
  CHECK ((outcome = 'succeeded' AND error_code IS NULL) OR (outcome = 'rejected' AND error_code IS NOT NULL))
);
CREATE INDEX command_receipts_retention ON fons_command_receipts(app_id, command_id, issued_at, retain_until);
