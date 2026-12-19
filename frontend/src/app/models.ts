export interface Session {
  username: string;
  is_admin: boolean;
}

export interface PublicConfig {
  signup_enabled: boolean;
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
