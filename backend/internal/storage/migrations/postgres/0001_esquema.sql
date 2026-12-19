-- Esquema completo de docs/PLAN.md § 3 para Postgres (Neon en producción).
-- Horas en timestamptz (UTC), fechas en date, precios en double precision.
-- user_key es el usuario de la sesión: el correo de la cuenta o el usuario
-- administrador del .env, que no vive en users.

CREATE TABLE users (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  email TEXT NOT NULL,
  password_hash TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '',
  email_verified BOOLEAN NOT NULL DEFAULT FALSE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_email_key ON users (lower(email));

CREATE TABLE identities (
  provider TEXT NOT NULL,
  provider_user_id TEXT NOT NULL,
  user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  email TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (provider, provider_user_id)
);
CREATE INDEX identities_user_idx ON identities(user_id);

CREATE TABLE sessions (
  token_hash TEXT PRIMARY KEY,
  user_key TEXT NOT NULL,
  user_agent TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL,
  expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX sessions_expires_idx ON sessions(expires_at);
CREATE INDEX sessions_user_idx ON sessions(user_key);

CREATE TABLE assets (
  id TEXT PRIMARY KEY,
  symbol TEXT NOT NULL,
  name TEXT NOT NULL,
  image TEXT NOT NULL DEFAULT '',
  rank INTEGER NOT NULL DEFAULT 0,
  price DOUBLE PRECISION NOT NULL,
  market_cap DOUBLE PRECISION NOT NULL DEFAULT 0,
  volume_24h DOUBLE PRECISION NOT NULL DEFAULT 0,
  high_24h DOUBLE PRECISION NOT NULL DEFAULT 0,
  low_24h DOUBLE PRECISION NOT NULL DEFAULT 0,
  change_1h DOUBLE PRECISION NOT NULL DEFAULT 0,
  change_24h DOUBLE PRECISION NOT NULL DEFAULT 0,
  change_7d DOUBLE PRECISION NOT NULL DEFAULT 0,
  last_updated TIMESTAMPTZ NOT NULL,
  recorded_at TIMESTAMPTZ NOT NULL,
  sparkline_7d JSONB NOT NULL DEFAULT '[]'
);
CREATE INDEX assets_rank_idx ON assets(rank);
CREATE INDEX assets_name_idx ON assets(name);
CREATE INDEX assets_symbol_idx ON assets(symbol);

CREATE TABLE price_history (
  asset_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
  recorded_at TIMESTAMPTZ NOT NULL,
  price DOUBLE PRECISION NOT NULL,
  PRIMARY KEY (asset_id, recorded_at)
);
CREATE INDEX price_history_recorded_idx ON price_history(recorded_at);

CREATE TABLE favorites (
  user_key TEXT NOT NULL,
  asset_id TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (user_key, asset_id)
);

CREATE TABLE alerts (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_key TEXT NOT NULL,
  target_kind TEXT NOT NULL CHECK (target_kind IN ('asset', 'currency')),
  target TEXT NOT NULL,
  condition TEXT NOT NULL CHECK (condition IN ('above', 'below', 'change_pct')),
  value DOUBLE PRECISION NOT NULL,
  channel TEXT NOT NULL CHECK (channel IN ('email', 'push', 'telegram', 'whatsapp')),
  active BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_triggered_at TIMESTAMPTZ
);
CREATE INDEX alerts_user_idx ON alerts(user_key);
CREATE INDEX alerts_target_idx ON alerts(target_kind, target) WHERE active;

CREATE TABLE alert_events (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  alert_id BIGINT NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
  triggered_at TIMESTAMPTZ NOT NULL,
  value DOUBLE PRECISION NOT NULL,
  channel TEXT NOT NULL,
  delivered_at TIMESTAMPTZ,
  error TEXT NOT NULL DEFAULT ''
);
CREATE INDEX alert_events_alert_idx ON alert_events(alert_id, triggered_at);

CREATE TABLE fx_rates (
  provider TEXT NOT NULL,
  base TEXT NOT NULL,
  currency TEXT NOT NULL,
  rate DOUBLE PRECISION NOT NULL,
  rate_date DATE NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (provider, base, currency, rate_date)
);
CREATE INDEX fx_rates_currency_idx ON fx_rates(provider, currency, rate_date);

CREATE TABLE exchange_quotes (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  source TEXT NOT NULL,
  house TEXT NOT NULL,
  house_name TEXT NOT NULL,
  branch TEXT NOT NULL DEFAULT '',
  currency TEXT NOT NULL,
  buy DOUBLE PRECISION NOT NULL,
  sell DOUBLE PRECISION NOT NULL,
  quoted_at TIMESTAMPTZ NOT NULL,
  seen_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX exchange_quotes_key_idx ON exchange_quotes(source, house, branch, currency, id);
CREATE INDEX exchange_quotes_seen_idx ON exchange_quotes(currency, seen_at);

CREATE TABLE indicators (
  name TEXT NOT NULL,
  date DATE NOT NULL,
  value DOUBLE PRECISION NOT NULL,
  label TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (name, date)
);

CREATE TABLE portfolio_tx (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_key TEXT NOT NULL,
  asset_id TEXT NOT NULL,
  side TEXT NOT NULL CHECK (side IN ('buy', 'sell')),
  quantity DOUBLE PRECISION NOT NULL CHECK (quantity > 0),
  price DOUBLE PRECISION NOT NULL CHECK (price >= 0),
  currency TEXT NOT NULL DEFAULT 'USD',
  executed_at TIMESTAMPTZ NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX portfolio_tx_user_idx ON portfolio_tx(user_key, executed_at);

CREATE TABLE events (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  level TEXT NOT NULL,
  event_type TEXT NOT NULL,
  message TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX events_created_idx ON events(created_at DESC);
