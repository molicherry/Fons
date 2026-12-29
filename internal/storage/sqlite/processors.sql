-- Optional fons.processors/0001. F1 control/0001 stays byte-for-byte intact.
ALTER TABLE extension_bindings ADD COLUMN mode TEXT NOT NULL DEFAULT 'single' CHECK(mode IN ('single','pipeline'));
CREATE TABLE extension_binding_members (
  app_id TEXT NOT NULL, extension_id TEXT NOT NULL,
  position INTEGER NOT NULL CHECK(typeof(position)='integer' AND position BETWEEN 0 AND 7),
  provider_id TEXT NOT NULL CHECK(length(provider_id) BETWEEN 1 AND 128),
  PRIMARY KEY(app_id,extension_id,position),
  UNIQUE(app_id,extension_id,provider_id),
  FOREIGN KEY(app_id,extension_id) REFERENCES extension_bindings(app_id,extension_id)
);
INSERT INTO extension_binding_members SELECT app_id,extension_id,0,provider_id FROM extension_bindings;
ALTER TABLE extension_bindings DROP COLUMN provider_id;

CREATE TABLE plugin_releases (
  app_id TEXT NOT NULL REFERENCES fons_meta(app_id), plugin_id TEXT NOT NULL,
  release TEXT NOT NULL CHECK(length(release)=71 AND substr(release,1,7)='sha256:' AND substr(release,8) NOT GLOB '*[^0-9a-f]*'),
  version TEXT NOT NULL, manifest_json TEXT NOT NULL CHECK(json_valid(manifest_json)),
  integrity_json TEXT NOT NULL CHECK(json_valid(integrity_json)),
  artifact_ref TEXT NOT NULL CHECK(artifact_ref=substr(release,8)),
  source_policy_ref TEXT NOT NULL CHECK(source_policy_ref='local-pinned'),
  published_at INTEGER NOT NULL,
  PRIMARY KEY(app_id,plugin_id,release)
);
CREATE INDEX plugin_versions ON plugin_releases(app_id,plugin_id,version);
CREATE TABLE plugin_activations (
  app_id TEXT NOT NULL, plugin_id TEXT NOT NULL,
  desired TEXT NOT NULL CHECK(desired IN ('enabled','disabled')), selected_release TEXT NOT NULL,
  revision INTEGER NOT NULL CHECK(typeof(revision)='integer' AND revision>0), updated_at INTEGER NOT NULL,
  PRIMARY KEY(app_id,plugin_id),
  FOREIGN KEY(app_id,plugin_id,selected_release) REFERENCES plugin_releases(app_id,plugin_id,release)
);
CREATE TABLE plugin_configs (
  app_id TEXT NOT NULL, plugin_id TEXT NOT NULL, contract_version TEXT NOT NULL,
  config_json TEXT NOT NULL CHECK(json_valid(config_json) AND json_type(config_json)='object'),
  revision INTEGER NOT NULL CHECK(typeof(revision)='integer' AND revision>0), updated_at INTEGER NOT NULL,
  PRIMARY KEY(app_id,plugin_id),
  FOREIGN KEY(app_id,plugin_id) REFERENCES plugin_activations(app_id,plugin_id)
);
CREATE TABLE capability_grants (
  app_id TEXT NOT NULL, plugin_id TEXT NOT NULL,
  revision INTEGER NOT NULL CHECK(typeof(revision)='integer' AND revision>0),
  grants_json TEXT NOT NULL CHECK(json_valid(grants_json) AND json_type(grants_json)='array'),
  updated_at INTEGER NOT NULL,
  PRIMARY KEY(app_id,plugin_id),
  FOREIGN KEY(app_id,plugin_id) REFERENCES plugin_activations(app_id,plugin_id)
);
CREATE TABLE plugin_observations (
  app_id TEXT NOT NULL, plugin_id TEXT NOT NULL, host_epoch TEXT NOT NULL, generation TEXT NOT NULL,
  release TEXT NOT NULL, state TEXT NOT NULL CHECK(state IN ('ready','blocked','stopped','needs-restart')),
  applied_selection_revision INTEGER, applied_config_revision INTEGER, applied_grant_revision INTEGER,
  contribution_states_json TEXT NOT NULL CHECK(json_valid(contribution_states_json)),
  error_code TEXT, updated_at INTEGER NOT NULL,
  PRIMARY KEY(app_id,plugin_id),
  FOREIGN KEY(app_id,plugin_id,release) REFERENCES plugin_releases(app_id,plugin_id,release),
  CHECK(state!='ready' OR (applied_selection_revision IS NOT NULL AND applied_config_revision IS NOT NULL AND applied_grant_revision IS NOT NULL AND error_code IS NULL))
);
UPDATE fons_meta SET framework_schema=2 WHERE slot=1 AND framework_schema=1;
