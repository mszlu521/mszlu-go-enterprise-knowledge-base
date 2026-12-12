INSERT INTO kb_documents (tenant, document_id, version, state, allowed_groups) VALUES
  ('beichen', 'runbook', 1, 'withdrawn', ARRAY['engineering','oncall']),
  ('beichen', 'runbook', 2, 'active', ARRAY['engineering','oncall']),
  ('beichen', 'security', 1, 'active', ARRAY['security']),
  ('other-company', 'vendor', 1, 'active', ARRAY['engineering'])
ON CONFLICT DO NOTHING;

INSERT INTO kb_chunks (chunk_id, tenant, document_id, version, source_ref, page_no, body) VALUES
  ('seed-runbook-v1', 'beichen', 'runbook', 1, '研发手册-v1.md#故障处置', 1, 'production API timeout: check alert scope and the latest release before rollback'),
  ('seed-runbook-v2', 'beichen', 'runbook', 2, '研发手册-v2.md#故障处置', 1, 'production API timeout: check alert scope and the latest release before rollback'),
  ('seed-security-1', 'beichen', 'security', 1, '信息安全制度.md#密钥轮换', 1, 'database credentials are held by the security group'),
  ('seed-vendor-1', 'other-company', 'vendor', 1, '供应商指南.md#维护窗口', 1, 'vendor maintenance window is Wednesday 02:00 to 03:00')
ON CONFLICT DO NOTHING;
