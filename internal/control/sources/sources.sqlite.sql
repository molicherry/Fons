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
