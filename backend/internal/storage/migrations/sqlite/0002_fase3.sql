-- Fase 3: mismas tablas nuevas que en Postgres (docs/PLAN.md § 3).
ALTER TABLE users ADD COLUMN name TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN email_verified INTEGER NOT NULL DEFAULT 0;

CREATE TABLE identities (
  provider TEXT NOT NULL,
  provider_user_id TEXT NOT NULL,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  email TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  PRIMARY KEY (provider, provider_user_id)
);
CREATE INDEX idx_identities_user ON identities(user_id);

CREATE TABLE sessions (
  token_hash TEXT PRIMARY KEY,
  user_key TEXT NOT NULL,
  user_agent TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL
);
CREATE INDEX idx_sessions_expires ON sessions(expires_at);
CREATE INDEX idx_sessions_user ON sessions(user_key);

CREATE TABLE alerts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_key TEXT NOT NULL,
  target_kind TEXT NOT NULL CHECK (target_kind IN ('asset', 'currency')),
  target TEXT NOT NULL,
  condition TEXT NOT NULL CHECK (condition IN ('above', 'below', 'change_pct')),
  value REAL NOT NULL,
  channel TEXT NOT NULL CHECK (channel IN ('email', 'push', 'telegram', 'whatsapp')),
  active INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  last_triggered_at TEXT
);
CREATE INDEX idx_alerts_user ON alerts(user_key);
CREATE INDEX idx_alerts_target ON alerts(target_kind, target) WHERE active = 1;

CREATE TABLE alert_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  alert_id INTEGER NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
  triggered_at TEXT NOT NULL,
  value REAL NOT NULL,
  channel TEXT NOT NULL,
  delivered_at TEXT,
  error TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_alert_events_alert ON alert_events(alert_id, triggered_at);

CREATE TABLE indicators (
  name TEXT NOT NULL,
  date TEXT NOT NULL,
  value REAL NOT NULL,
  label TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (name, date)
);

CREATE TABLE portfolio_tx (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_key TEXT NOT NULL,
  asset_id TEXT NOT NULL,
  side TEXT NOT NULL CHECK (side IN ('buy', 'sell')),
  quantity REAL NOT NULL CHECK (quantity > 0),
  price REAL NOT NULL CHECK (price >= 0),
  currency TEXT NOT NULL DEFAULT 'USD',
  executed_at TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE INDEX idx_portfolio_tx_user ON portfolio_tx(user_key, executed_at);
