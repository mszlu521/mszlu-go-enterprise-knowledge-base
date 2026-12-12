CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE IF NOT EXISTS kb_embeddings (
    chunk_id text NOT NULL REFERENCES kb_chunks(chunk_id) ON DELETE CASCADE,
    model_id text NOT NULL CHECK (length(model_id) BETWEEN 1 AND 128),
    embedding vector(1024) NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (chunk_id, model_id)
);

CREATE INDEX IF NOT EXISTS kb_embeddings_model_idx ON kb_embeddings (model_id);
