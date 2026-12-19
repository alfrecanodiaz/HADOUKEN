-- Historial largo (docs/PLAN.md fase 5): estado de la carga inicial por activo.
-- price_history ya existe; la compactación la deja escalonada (minuto 24 h,
-- hora 90 días, día después).
CREATE TABLE history_backfill (
  asset_id TEXT PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
  status TEXT NOT NULL CHECK (status IN ('requested', 'done', 'failed')),
  source TEXT NOT NULL DEFAULT '',
  points INTEGER NOT NULL DEFAULT 0,
  attempts INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  updated_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX history_backfill_status_idx ON history_backfill(status, updated_at);
