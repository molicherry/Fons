CREATE TABLE plugin_releases (
 app_id TEXT NOT NULL REFERENCES fons_meta(app_id),plugin_id TEXT NOT NULL,
 release TEXT NOT NULL CHECK(length(release)=71 AND substr(release,1,7)='sha256:'),
 version TEXT NOT NULL,manifest_json TEXT NOT NULL,integrity_json TEXT NOT NULL,
 artifact_ref TEXT NOT NULL CHECK(artifact_ref=substr(release,8)),
 source_policy_ref TEXT NOT NULL CHECK(source_policy_ref='local-pinned'),
 published_at BIGINT NOT NULL,
 PRIMARY KEY(app_id,plugin_id,release),UNIQUE(app_id,release)
);
CREATE TABLE plugin_activations (
 app_id TEXT NOT NULL,plugin_id TEXT NOT NULL,selected_release TEXT NOT NULL,
 desired TEXT NOT NULL CHECK(desired IN ('enabled','disabled')),
 revision BIGINT NOT NULL CHECK(revision>0 AND revision<=9223372036854775807),updated_at BIGINT NOT NULL,
 PRIMARY KEY(app_id,plugin_id),FOREIGN KEY(app_id,plugin_id,selected_release) REFERENCES plugin_releases(app_id,plugin_id,release)
);
CREATE TABLE plugin_observations (
 app_id TEXT NOT NULL,plugin_id TEXT NOT NULL,release TEXT NOT NULL,
 host_epoch TEXT NOT NULL,generation TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('ready','blocked','stopped')),
 applied_selection_revision BIGINT NOT NULL,error_code TEXT,updated_at BIGINT NOT NULL,
 PRIMARY KEY(app_id,plugin_id),FOREIGN KEY(app_id,plugin_id,release) REFERENCES plugin_releases(app_id,plugin_id,release)
);
