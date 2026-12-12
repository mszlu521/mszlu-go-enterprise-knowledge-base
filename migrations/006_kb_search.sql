CREATE TABLE IF NOT EXISTS kb_documents (
    tenant text NOT NULL,
    document_id text NOT NULL,
    version integer NOT NULL CHECK (version > 0),
    state text NOT NULL CHECK (state IN ('active', 'withdrawn')),
    allowed_groups text[] NOT NULL CHECK (cardinality(allowed_groups) > 0),
    PRIMARY KEY (tenant, document_id, version)
);

CREATE UNIQUE INDEX IF NOT EXISTS kb_documents_one_active_version_idx
    ON kb_documents (tenant, document_id)
    WHERE state = 'active';

CREATE TABLE IF NOT EXISTS kb_chunks (
    chunk_id text PRIMARY KEY,
    tenant text NOT NULL,
    document_id text NOT NULL,
    version integer NOT NULL,
    source_ref text NOT NULL,
    page_no integer NOT NULL CHECK (page_no > 0),
    body text NOT NULL,
    search_vector tsvector GENERATED ALWAYS AS (to_tsvector('simple', body)) STORED,
    FOREIGN KEY (tenant, document_id, version) REFERENCES kb_documents(tenant, document_id, version)
);

CREATE INDEX IF NOT EXISTS kb_chunks_search_vector_idx ON kb_chunks USING gin (search_vector);
CREATE INDEX IF NOT EXISTS kb_documents_acl_idx ON kb_documents USING gin (allowed_groups);
