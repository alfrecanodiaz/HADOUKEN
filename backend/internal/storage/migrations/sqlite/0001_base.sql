-- Esquema de las fases 1 y 2. Usa IF NOT EXISTS porque las bases locales
-- creadas antes de las migraciones versionadas ya tienen estas tablas.
CREATE TABLE IF NOT EXISTS assets (
  id TEXT PRIMARY KEY,
  symbol TEXT NOT NULL,
  name TEXT NOT NULL,
  image TEXT NOT NULL DEFAULT '',
  rank INTEGER NOT NULL DEFAULT 0,
  price REAL NOT NULL,
  market_cap REAL NOT NULL DEFAULT 0,
  volume_24h REAL NOT NULL DEFAULT 0,
  high_24h REAL NOT NULL DEFAULT 0,
  low_24h REAL NOT NULL DEFAULT 0,
  change_1h REAL NOT NULL DEFAULT 0,
  change_24h REAL NOT NULL DEFAULT 0,
  change_7d REAL NOT NULL DEFAULT 0,
  last_updated TEXT NOT NULL,
  recorded_at TEXT NOT NULL,
  sparkline_7d TEXT NOT NULL DEFAULT '[]'
);
CREATE TABLE IF NOT EXISTS price_history (
  asset_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
  recorded_at TEXT NOT NULL,
  price REAL NOT NULL,
  PRIMARY KEY (asset_id, recorded_at)
);
CREATE INDEX IF NOT EXISTS idx_price_history_recorded ON price_history(recorded_at);
CREATE INDEX IF NOT EXISTS idx_assets_rank ON assets(rank);
CREATE INDEX IF NOT EXISTS idx_assets_name ON assets(name);
CREATE TABLE IF NOT EXISTS events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  level TEXT NOT NULL,
  event_type TEXT NOT NULL,
  message TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_events_created ON events(created_at DESC);
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  email TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS favorites (
  user_key TEXT NOT NULL,
  asset_id TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (user_key, asset_id)
);
CREATE TABLE IF NOT EXISTS fx_rates (
  provider TEXT NOT NULL,
  base TEXT NOT NULL,
  currency TEXT NOT NULL,
  rate REAL NOT NULL,
  rate_date TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (provider, base, currency, rate_date)
);
CREATE INDEX IF NOT EXISTS idx_fx_rates_currency ON fx_rates(provider, currency, rate_date);
CREATE TABLE IF NOT EXISTS exchange_quotes (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  source TEXT NOT NULL,
  house TEXT NOT NULL,
  house_name TEXT NOT NULL,
  branch TEXT NOT NULL DEFAULT '',
  currency TEXT NOT NULL,
  buy REAL NOT NULL,
  sell REAL NOT NULL,
  quoted_at TEXT NOT NULL,
  seen_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_exchange_quotes_key ON exchange_quotes(source, house, branch, currency, id);
CREATE INDEX IF NOT EXISTS idx_exchange_quotes_seen ON exchange_quotes(currency, seen_at);
