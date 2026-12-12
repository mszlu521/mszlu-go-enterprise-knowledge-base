BEGIN;

DO $$
BEGIN
    IF current_database() <> 'kb_lab_restore' THEN
        RAISE EXCEPTION 'Use the isolated kb_lab_restore database for this exercise';
    END IF;
END;
$$;

CREATE TABLE IF NOT EXISTS kb_revocation_events (
    event_id text PRIMARY KEY,
    tenant text NOT NULL,
    document_id text NOT NULL,
    version integer NOT NULL CHECK (version > 0),
    reason text NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant, document_id, version)
);

INSERT INTO kb_revocation_events (event_id, tenant, document_id, version, reason)
VALUES ('revoke-beichen-runbook-v2', 'beichen', 'runbook', 2, 'runbook withdrawal drill')
ON CONFLICT (event_id) DO NOTHING;

UPDATE kb_documents
SET state = 'withdrawn'
WHERE tenant = 'beichen' AND document_id = 'runbook' AND version = 2 AND state = 'active';

DELETE FROM kb_chunks
WHERE tenant = 'beichen' AND document_id = 'runbook' AND version = 2;

COMMIT;
