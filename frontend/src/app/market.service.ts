import { HttpClient, HttpParams } from '@angular/common/http';
import { Injectable } from '@angular/core';
import {
  AlertEventList,
  AlertList,
  NewAlert,
  PriceAlert,
  PushSubscriptionBody,
  TelegramLinkResponse,
  Asset,
  AssetSort,
  Dashboard,
  FavoriteList,
  PublicConfig,
  EventList,
  ExchangeBoard,
  FXHistory,
  FXList,
  History,
  NewPortfolioTx,
  PaginatedAssets,
  Portfolio,
  PortfolioHistory,
  PortfolioTx,
  Session,
} from './models';

const withCredentials = { withCredentials: true };

@Injectable({ providedIn: 'root' })
export class MarketService {
  private readonly base = '/api/v1';

  constructor(private readonly http: HttpClient) {}

  session() {
    return this.http.get<Session>(`${this.base}/session`, withCredentials);
  }

  login(username: string, password: string) {
    return this.http.post<Session>(`${this.base}/login`, {
      username,
      password,
    });
  }

  config() {
    return this.http.get<PublicConfig>(`${this.base}/config`);
  }

  register(email: string, password: string) {
    return this.http.post<Session>(`${this.base}/register`, { email, password }, withCredentials);
  }

  favorites() {
    return this.http.get<FavoriteList>(`${this.base}/favorites`, withCredentials);
  }

  setFavorite(assetId: string, on: boolean) {
    const url = `${this.base}/favorites/${encodeURIComponent(assetId)}`;
    return on ? this.http.put<void>(url, {}, withCredentials) : this.http.delete<void>(url, withCredentials);
  }

  logout() {
    return this.http.post<void>(`${this.base}/logout`, {}, withCredentials);
  }

  dashboard() {
    return this.http.get<Dashboard>(`${this.base}/dashboard`, withCredentials);
  }

  assets(page: number, pageSize: number, search: string, sort: AssetSort = '', onlyFavorites = false) {
    let params = new HttpParams()
      .set('page', page)
      .set('page_size', pageSize)
      .set('search', search);
    if (sort) {
      params = params.set('sort', sort);
    }
    if (onlyFavorites) {
      params = params.set('favorites', '1');
    }
    return this.http.get<PaginatedAssets>(`${this.base}/assets`, {
      params,
      ...withCredentials,
    });
  }

  asset(assetId: string) {
    return this.http.get<Asset>(`${this.base}/assets/${encodeURIComponent(assetId)}`, withCredentials);
  }

  history(assetId: string, hours: number) {
    const params = new HttpParams().set('hours', hours);
    return this.http.get<History>(
      `${this.base}/assets/${encodeURIComponent(assetId)}/history`,
      { params, ...withCredentials },
    );
  }

  /** Tipo de cambio oficial del BCP (guaraníes por unidad) con el día anterior. */
  fx(provider = 'BCP') {
    return this.http.get<FXList>(`${this.base}/fx`, {
      params: new HttpParams().set('provider', provider),
      ...withCredentials,
    });
  }

  fxHistory(currency: string, days: number) {
    return this.http.get<FXHistory>(`${this.base}/fx/${encodeURIComponent(currency)}/history`, {
      params: new HttpParams().set('days', days),
      ...withCredentials,
    });
  }

  /** Pizarra de casas de cambio de una moneda. */
  exchanges(currency: string) {
    return this.http.get<ExchangeBoard>(`${this.base}/exchanges`, {
      params: new HttpParams().set('currency', currency),
      ...withCredentials,
    });
  }

  /** Cartera del usuario: tenencias, totales en USD y ₲ y operaciones. */
  portfolio() {
    return this.http.get<Portfolio>(`${this.base}/portfolio`, withCredentials);
  }

  /** Evolución del valor de la cartera; `days` 0 es desde la primera operación. */
  portfolioHistory(days: number) {
    return this.http.get<PortfolioHistory>(`${this.base}/portfolio/history`, {
      params: new HttpParams().set('days', days),
      ...withCredentials,
    });
  }

  addPortfolioTx(tx: NewPortfolioTx) {
    return this.http.post<PortfolioTx>(`${this.base}/portfolio/transactions`, tx, withCredentials);
  }

  deletePortfolioTx(id: number) {
    return this.http.delete<void>(`${this.base}/portfolio/transactions/${id}`, withCredentials);
  }

  /** Alertas de la cuenta con el valor actual de cada objetivo y el estado de los canales. */
  alerts() {
    return this.http.get<AlertList>(`${this.base}/alerts`, withCredentials);
  }

  createAlert(alert: NewAlert) {
    return this.http.post<PriceAlert>(`${this.base}/alerts`, alert, withCredentials);
  }

  setAlertActive(id: number, active: boolean) {
    return this.http.patch<void>(`${this.base}/alerts/${id}`, { active }, withCredentials);
  }

  deleteAlert(id: number) {
    return this.http.delete<void>(`${this.base}/alerts/${id}`, withCredentials);
  }

  alertEvents() {
    return this.http.get<AlertEventList>(`${this.base}/alerts/events`, withCredentials);
  }

  testAlert() {
    return this.http.post<{ results: Record<string, string> }>(`${this.base}/alerts/test`, {}, withCredentials);
  }

  subscribePush(subscription: PushSubscriptionBody) {
    return this.http.post<void>(`${this.base}/push/subscriptions`, subscription, withCredentials);
  }

  unsubscribePush(endpoint: string) {
    return this.http.delete<void>(`${this.base}/push/subscriptions`, { body: { endpoint }, ...withCredentials });
  }

  linkTelegram() {
    return this.http.post<TelegramLinkResponse>(`${this.base}/telegram/link`, {}, withCredentials);
  }

  unlinkTelegram() {
    return this.http.delete<void>(`${this.base}/telegram/link`, withCredentials);
  }

  events() {
    return this.http.get<EventList>(`${this.base}/events`, {
      params: new HttpParams().set('limit', 8),
      ...withCredentials,
    });
  }
}
