export interface Session {
  username: string;
  is_admin: boolean;
}

export interface PublicConfig {
  signup_enabled: boolean;
  /** Canales de alertas configurados en el servidor; sin ninguno, las alertas se ocultan. */
  alerts?: AlertServerChannels;
}

export interface AlertServerChannels {
  push: boolean;
  telegram: boolean;
}

export interface FearGreed {
  value: number;
  classification: string;
  label: string;
  source: string;
  updated_at: string;
}

export type AssetSort = '' | 'gainers' | 'losers' | 'volume';

export interface Asset {
  id: string;
  symbol: string;
  name: string;
  image: string;
  rank: number;
  price: number;
  market_cap: number;
  volume_24h: number;
  high_24h: number;
  low_24h: number;
  change_1h: number;
  change_24h: number;
  change_7d: number;
  last_updated: string;
  recorded_at: string;
  sparkline_7d: number[];
}

export interface FXRate {
  provider?: string;
  base: string;
  currency: string;
  rate: number;
  rate_date: string;
  updated_at: string;
}

export interface SyncStatus {
  coingecko_configured: boolean;
  market_last_attempt?: string;
  market_last_success?: string;
  market_error?: string;
  market_assets: number;
  market_complete: boolean;
  market_source?: string;
  fx_last_success?: string;
  fx_error?: string;
  fear_greed?: FearGreed;
  refresh_seconds: number;
  bcp_last_success?: string;
  bcp_error?: string;
  exchange_sources?: Record<string, { last_attempt?: string; last_success?: string; error?: string; quotes: number }>;
  exchange_refresh_minutes?: number;
}

export interface Dashboard {
  summary: {
    assets: number;
    market_cap: number;
    volume_24h: number;
    btc_dominance: number;
    eth_dominance: number;
    updated_at: string;
  };
  fx: FXRate[];
  sync: SyncStatus;
}

export interface PaginatedAssets {
  items: Asset[];
  total: number;
  page: number;
  page_size: number;
}

export interface HistoryPoint {
  at: string;
  price: number;
}

export interface EventItem {
  id: number;
  level: string;
  type: string;
  message: string;
  created_at: string;
}

export interface EventList {
  items: EventItem[];
}

/** Estado de la carga del historial largo: '' sin pedir, en curso, hecha o fallida. */
export type BackfillState = '' | 'requested' | 'done' | 'failed';

export interface History {
  items: HistoryPoint[];
  hours: number;
  /** Carga inicial del último año desde CoinGecko (o Binance de respaldo). */
  backfill?: BackfillState;
  /** Quién aporta la serie: «Hadouken», «Hadouken y CoinGecko» o «Hadouken y Binance». */
  source?: string;
}

export interface FavoriteList {
  items: string[];
}

/** Tasa del BCP: guaraníes por unidad de `base` (currency = PYG). */
export interface FXQuote extends FXRate {
  prev_rate?: number;
  prev_date?: string;
}

export interface FXList {
  provider: string;
  source: string;
  rate_date: string;
  items: FXQuote[];
  last_success?: string;
  error?: string;
}

export interface FXPoint {
  date: string;
  rate: number;
}

export interface FXHistory {
  provider: string;
  source: string;
  currency: string;
  days: number;
  items: FXPoint[];
}

export interface BoardRow {
  house: string;
  name: string;
  branch?: string;
  branches: number;
  buy: number;
  sell: number;
  quoted_at: string;
  source: string;
  source_name: string;
  stale: boolean;
  best_buy: boolean;
  best_sell: boolean;
  alt_source?: string;
}

export interface BoardSource {
  source: string;
  name: string;
  quoted_at: string;
  stale: boolean;
}

/** Pizarra de casas de cambio de una moneda (GET /api/v1/exchanges). */
export interface ExchangeBoard {
  currency: string;
  houses: BoardRow[];
  references: BoardRow[];
  best_buy?: BoardRow;
  best_sell?: BoardRow;
  sources: BoardSource[];
  stale: boolean;
}

/** Lado de una operación de la cartera. */
export type TxSide = 'buy' | 'sell';

/** Moneda del precio de una operación. */
export type TxCurrency = 'USD' | 'PYG';

/** Operación de la cartera (precio por unidad en `currency`). */
export interface PortfolioTx {
  id: number;
  asset_id: string;
  side: TxSide;
  quantity: number;
  price: number;
  currency: TxCurrency;
  executed_at: string;
  note: string;
  symbol: string;
  name: string;
  image: string;
  total: number;
}

/** Tenencia abierta valuada al precio actual (método de costo promedio). */
export interface Holding {
  asset_id: string;
  symbol: string;
  name: string;
  image: string;
  price: number;
  change_24h: number;
  has_price: boolean;
  quantity: number;
  value_usd: number;
  value_pyg: number;
  avg_cost_usd: number;
  cost_usd: number;
  cost_pyg: number;
  pnl_usd: number;
  pnl_pct: number;
  pnl_pyg: number;
  pnl_pyg_pct: number;
  realized_usd: number;
  day_change_usd: number;
  share: number;
}

export interface PortfolioTotals {
  value_usd: number;
  value_pyg: number;
  cost_usd: number;
  cost_pyg: number;
  pnl_usd: number;
  pnl_pct: number;
  pnl_pyg: number;
  pnl_pyg_pct: number;
  realized_usd: number;
  realized_pyg: number;
  day_change_usd: number;
  day_change_pct: number;
}

/** GET /api/v1/portfolio */
export interface Portfolio {
  holdings: Holding[];
  totals: PortfolioTotals;
  /** false mientras no haya tasas del BCP: no se muestran montos en guaraníes. */
  has_pyg: boolean;
  /** Alguna compra es anterior al histórico del BCP guardado: su costo en ₲ es aproximado. */
  pyg_approx: boolean;
  usd_pyg: number;
  rate_date: string;
  transactions: PortfolioTx[];
  market_source: string;
  fx_source: string;
}

export interface PortfolioPoint {
  at: string;
  value_usd: number;
  cost_usd: number;
  value_pyg?: number;
  cost_pyg?: number;
}

/** GET /api/v1/portfolio/history */
export interface PortfolioHistory {
  items: PortfolioPoint[];
  days: number;
  source?: string;
}

export interface NewPortfolioTx {
  asset_id: string;
  side: TxSide;
  quantity: number;
  price: number;
  currency: TxCurrency;
  executed_at: string;
  note: string;
}

// Alertas de precio (fase 6)

export type AlertTargetKind = 'asset' | 'currency';
export type AlertCondition = 'above' | 'below' | 'change_pct';
/** Fuente de una alerta de divisa: oficial del BCP, mejor venta o mejor compra en casas. */
export type AlertSource = '' | 'BCP' | 'sell' | 'buy';
export type AlertChannel = 'push' | 'telegram';

/** Valor actual del objetivo de una alerta, con su nombre y su fuente. */
export interface AlertReading {
  value: number;
  name: string;
  symbol?: string;
  image?: string;
  source: string;
  where?: string;
  stale?: boolean;
}

export interface PriceAlert {
  id: number;
  target_kind: AlertTargetKind;
  target: string;
  source: AlertSource;
  condition: AlertCondition;
  value: number;
  base_value: number;
  channels: AlertChannel[];
  active: boolean;
  armed: boolean;
  last_value: number;
  created_at: string;
  last_triggered_at?: string;
  current: AlertReading;
  available: boolean;
  path: string;
}

export interface NewAlert {
  target_kind: AlertTargetKind;
  target: string;
  source: AlertSource;
  condition: AlertCondition;
  value: number;
  channels: AlertChannel[];
}

export interface AlertChannels {
  push: { enabled: boolean; public_key?: string; subscriptions?: number };
  telegram: { enabled: boolean; linked: boolean; chat_name?: string; linked_at?: string };
}

export interface AlertLimits {
  max_alerts: number;
  min_gap_minutes: number;
  rearm_margin: number;
  max_per_hour: number;
  min_change_pct: number;
  max_change_pct: number;
}

export interface AlertList {
  items: PriceAlert[];
  channels: AlertChannels;
  limits: AlertLimits;
}

export interface AlertEvent {
  id: number;
  alert_id: number;
  triggered_at: string;
  value: number;
  channel: AlertChannel;
  title: string;
  body: string;
  delivered_at?: string;
  error?: string;
}

export interface AlertEventList {
  items: AlertEvent[];
}

export interface TelegramLinkResponse {
  url: string;
  expires_at: string;
}

/** Suscripción de Web Push como la entrega PushSubscription.toJSON(). */
export interface PushSubscriptionBody {
  endpoint: string;
  expirationTime?: number | null;
  keys: { p256dh: string; auth: string };
}
