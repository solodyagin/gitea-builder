CREATE TABLE build_artifact_manifests (
 build_id BIGINT PRIMARY KEY REFERENCES builds(id) ON DELETE CASCADE,
 artifacts TEXT NOT NULL
);
INSERT INTO build_artifact_manifests(build_id, artifacts)
SELECT source_release.artifact_build_id, source_release.artifacts
FROM releases AS source_release
WHERE source_release.id IN (
 SELECT MIN(snapshot.id)
 FROM releases AS snapshot
 JOIN builds AS source_build ON source_build.id = snapshot.artifact_build_id AND source_build.project_id = snapshot.project_id
 WHERE snapshot.artifacts NOT IN ('[]', 'null')
 GROUP BY snapshot.artifact_build_id
);
