CREATE INDEX IF NOT EXISTS operations_public_time ON operations(substr('00000000000000000000'||json_extract(payload,'$.timestamp'),-20),id);

CREATE VIEW IF NOT EXISTS current_recognition AS
SELECT r.operation_id,r.payload,r.updated_at,s.generation AS source_generation
FROM remote_recognition r
JOIN recognition_bindings b ON b.operation_id=r.operation_id
JOIN recognition_sources s ON s.scope=b.scope AND s.epoch=b.epoch
JOIN operations o ON o.id=r.operation_id AND o.canonical=1
WHERE b.chain_generation=COALESCE((SELECT generation FROM chain_generations WHERE id=b.scope),'00000000000000000001');
