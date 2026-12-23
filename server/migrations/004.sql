-- Previous versions classified every direct reading as iOS. Preserve the
-- stored label, but treat it as provisional unless metadata corroborates it.
ALTER TABLE nodes ADD COLUMN source_inferred INTEGER NOT NULL DEFAULT 0;
UPDATE nodes SET source_inferred=1 WHERE source='ios' AND meta->>'source' IS NOT 'ios';
-- Old direct status packets were stored verbatim but their explicit source
-- was ignored. Recover valid declarations only for otherwise unbound nodes.
UPDATE nodes SET source=status->>'source', source_inferred=0
 WHERE (source='' OR source_inferred=1)
   AND json_type(status,'$.source')='text'
   AND length(status->>'source') BETWEEN 1 AND 64
   AND status->>'source' GLOB '[a-zA-Z0-9]*'
   AND status->>'source' NOT GLOB '*[^a-zA-Z0-9_.-]*'
   AND instr(status->>'source',char(0))=0
   AND json_type(status,'$.gateway_session_id') IS NULL
   AND status->>'gateway' IS NOT 'landslided';
ALTER TABLE readings ADD COLUMN light_lux REAL AS (data->>'light_lux');
PRAGMA user_version=4;
