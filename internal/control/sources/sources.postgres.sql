CREATE TABLE data_sources (
    app_id TEXT NOT NULL,
    source_id TEXT NOT NULL,
    expected_storage_identity TEXT NOT NULL,
    driver_id TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    connection_ref TEXT NOT NULL,
    namespace TEXT NOT NULL,
    usage TEXT NOT NULL CHECK (usage IN ('control','business','control-business','cache')),
    config_json JSONB NOT NULL,
    budget_json JSONB NOT NULL,
    config_revision BIGINT NOT NULL CHECK (config_revision > 0),
    enabled BOOLEAN NOT NULL,
    PRIMARY KEY (app_id, source_id),
    UNIQUE (app_id, expected_storage_identity)
);

CREATE TABLE data_source_bindings (
    app_id TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    binding_id TEXT NOT NULL,
    source_id TEXT NOT NULL,
    required BOOLEAN NOT NULL,
    required_capabilities_json JSONB NOT NULL,
    degradation_id TEXT,
    revision BIGINT NOT NULL CHECK (revision > 0),
    PRIMARY KEY (app_id, owner_id, binding_id),
    FOREIGN KEY (app_id, source_id) REFERENCES data_sources(app_id, source_id),
    CHECK (NOT required OR degradation_id IS NULL)
);

CREATE TABLE data_source_observations (
    app_id TEXT NOT NULL,
    source_id TEXT NOT NULL,
    generation TEXT NOT NULL,
    host_epoch TEXT NOT NULL,
    applied_config_revision BIGINT NOT NULL CHECK (applied_config_revision > 0),
    state TEXT NOT NULL CHECK (state IN ('preparing','ready','draining','stopped','blocked','failed','needs-restart')),
    capabilities_json JSONB NOT NULL,
    last_error_code TEXT,
    PRIMARY KEY (app_id, source_id),
    FOREIGN KEY (app_id, source_id) REFERENCES data_sources(app_id, source_id)
);
