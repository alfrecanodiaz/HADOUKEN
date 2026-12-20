-- Fase 6, alertas: las tablas alerts y alert_events de la fase 3 nunca se
-- usaron (no tenían pantallas), así que se rehacen con lo que piden las
-- alertas reales: fuente del dato del guaraní, varios canales por alerta,
-- estado armado (anti-spam con histéresis) y valor de referencia para «cambia %».
DROP TABLE IF EXISTS alert_events;
DROP TABLE IF EXISTS alerts;

CREATE TABLE alerts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_key TEXT NOT NULL,
  target_kind TEXT NOT NULL CHECK (target_kind IN ('asset', 'currency')),
  target TEXT NOT NULL,
  source TEXT NOT NULL DEFAULT '' CHECK (source IN ('', 'BCP', 'sell', 'buy')),
  condition TEXT NOT NULL CHECK (condition IN ('above', 'below', 'change_pct')),
  value REAL NOT NULL,
  base_value REAL NOT NULL DEFAULT 0,
  channels TEXT NOT NULL,
  active INTEGER NOT NULL DEFAULT 1,
  armed INTEGER NOT NULL DEFAULT 1,
  last_value REAL NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  last_triggered_at TEXT
);
CREATE INDEX idx_alerts_user ON alerts(user_key);
CREATE INDEX idx_alerts_target ON alerts(target_kind, target) WHERE active = 1;

CREATE TABLE alert_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  alert_id INTEGER NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
  user_key TEXT NOT NULL,
  triggered_at TEXT NOT NULL,
  value REAL NOT NULL,
  channel TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL DEFAULT '',
  delivered_at TEXT,
  error TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_alert_events_alert ON alert_events(alert_id, triggered_at);
CREATE INDEX idx_alert_events_user ON alert_events(user_key, triggered_at);

-- Suscripciones de Web Push: una por navegador.
CREATE TABLE push_subscriptions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_key TEXT NOT NULL,
  endpoint TEXT NOT NULL UNIQUE,
  p256dh TEXT NOT NULL,
  auth TEXT NOT NULL,
  user_agent TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  last_success_at TEXT,
  failures INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_push_subscriptions_user ON push_subscriptions(user_key);

-- Telegram: chat vinculado por cuenta y códigos de vinculación de un solo uso.
CREATE TABLE telegram_links (
  user_key TEXT PRIMARY KEY,
  chat_id INTEGER NOT NULL UNIQUE,
  chat_name TEXT NOT NULL DEFAULT '',
  linked_at TEXT NOT NULL
);

CREATE TABLE telegram_link_codes (
  code_hash TEXT PRIMARY KEY,
  user_key TEXT NOT NULL,
  expires_at TEXT NOT NULL
);
CREATE INDEX idx_telegram_link_codes_user ON telegram_link_codes(user_key);

-- Estado chico de los workers (por ejemplo, el último update leído de Telegram).
CREATE TABLE worker_state (
  name TEXT PRIMARY KEY,
  value TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
