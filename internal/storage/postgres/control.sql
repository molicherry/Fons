CREATE TABLE fons_meta (
  slot BIGINT PRIMARY KEY CHECK (slot = 1),
  app_id TEXT NOT NULL UNIQUE REFERENCES fons_ownership(app_id),
  framework_schema BIGINT NOT NULL CHECK (framework_schema > 0),
  created_at BIGINT NOT NULL CHECK (created_at >= 0)
);

CREATE TABLE module_configs (
  app_id TEXT NOT NULL REFERENCES fons_meta(app_id),
  module_id TEXT NOT NULL CHECK (length(module_id) BETWEEN 1 AND 255),
  contract_version TEXT NOT NULL CHECK (length(contract_version) > 0),
  config_json TEXT NOT NULL CHECK (config_json IS JSON OBJECT),
  revision BIGINT NOT NULL CHECK (revision > 0),
  updated_at BIGINT NOT NULL,
  PRIMARY KEY (app_id, module_id)
);

CREATE TABLE module_selections (
  app_id TEXT NOT NULL REFERENCES fons_meta(app_id),
  module_id TEXT NOT NULL CHECK (length(module_id) BETWEEN 1 AND 255),
  desired TEXT NOT NULL CHECK (desired IN ('enabled', 'disabled')),
  release TEXT NOT NULL CHECK (length(release) > 0),
  revision BIGINT NOT NULL CHECK (revision > 0),
  updated_at BIGINT NOT NULL,
  PRIMARY KEY (app_id, module_id)
);

CREATE TABLE module_observations (
  app_id TEXT NOT NULL,
  module_id TEXT NOT NULL,
  host_epoch TEXT NOT NULL CHECK (length(host_epoch) BETWEEN 1 AND 128),
  generation TEXT NOT NULL CHECK (length(generation) BETWEEN 1 AND 128),
  state TEXT NOT NULL CHECK (state IN ('preparing', 'ready', 'draining', 'stopped', 'blocked', 'failed', 'needs-restart')),
  applied_selection_revision BIGINT NOT NULL CHECK (applied_selection_revision >= 0),
  applied_config_revision BIGINT NOT NULL CHECK (applied_config_revision >= 0),
  error_code TEXT,
  updated_at BIGINT NOT NULL,
  PRIMARY KEY (app_id, module_id),
  FOREIGN KEY (app_id, module_id) REFERENCES module_selections(app_id, module_id)
);

CREATE TABLE extension_bindings (
  app_id TEXT NOT NULL REFERENCES fons_meta(app_id),
  extension_id TEXT NOT NULL CHECK (length(extension_id) BETWEEN 1 AND 255),
  contract_version TEXT NOT NULL CHECK (length(contract_version) > 0),
  provider_id TEXT NOT NULL CHECK (length(provider_id) BETWEEN 1 AND 255),
  revision BIGINT NOT NULL CHECK (revision > 0),
  updated_at BIGINT NOT NULL,
  PRIMARY KEY (app_id, extension_id)
);

CREATE TABLE runtime_operations (
  app_id TEXT NOT NULL REFERENCES fons_meta(app_id),
  operation_id TEXT NOT NULL CHECK (length(operation_id) BETWEEN 1 AND 128),
  kind TEXT NOT NULL CHECK (length(kind) > 0),
  target_id TEXT NOT NULL CHECK (length(target_id) BETWEEN 1 AND 255),
  request_digest TEXT NOT NULL CHECK (length(request_digest) = 64 AND request_digest ~ '^[0-9a-f]+$'),
  expected_revision BIGINT NOT NULL CHECK (expected_revision >= 0),
  state TEXT NOT NULL CHECK (state IN ('staged', 'running', 'succeeded', 'failed', 'pending-reconcile')),
  step TEXT NOT NULL CHECK (length(step) > 0),
  target_json TEXT NOT NULL CHECK (target_json IS JSON OBJECT),
  last_error_code TEXT,
  created_at BIGINT NOT NULL,
  updated_at BIGINT NOT NULL,
  PRIMARY KEY (app_id, operation_id)
);
CREATE INDEX runtime_operations_reconcile ON runtime_operations(app_id, state, created_at);
