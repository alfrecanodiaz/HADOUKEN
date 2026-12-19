import {
  afterNextRender,
  AfterViewInit,
  ChangeDetectorRef,
  Component,
  effect,
  inject,
  Injector,
  OnDestroy,
  untracked,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { catchError, forkJoin, of, Subscription } from 'rxjs';
import { Layout } from '../../layout';
import { MarketStore } from '../../market-store';
import { MarketService } from '../../market.service';
import { Coin } from '../../ui/coin';
import { Trend } from '../../ui/trend';
import {
  buildHeadline,
  changePercent,
  currencyName,
  formatDayMonth,
  formatGuarani,
  formatCompact,
  formatCount,
  formatLongDate,
  formatNumber,
  formatPercent,
  formatPrice,
  formatShare,
  formatTime,
  gaugePoint,
  Headline,
  linePath,
  trendClass,
} from '../../format';
import {
  Asset,
  AssetSort,
  BoardRow,
  EventItem,
  ExchangeBoard,
  FearGreed,
  FXPoint,
  FXQuote,
  FXRate,
} from '../../models';

/** Unidad del conversor: cuántas unidades de ella equivalen a 1 USD. */
interface ConverterUnit {
  code: string;
  label: string;
  perUsd: number;
}

type BoardSortKey = 'sell' | 'buy' | 'name' | 'time';

/** Monedas con pizarra de casas de cambio (sección «Guaraní»). */
const BOARD_CURRENCIES: { code: string; label: string }[] = [
  { code: 'USD', label: 'Dólar' },
  { code: 'BRL', label: 'Real' },
  { code: 'ARS', label: 'Peso argentino' },
  { code: 'EUR', label: 'Euro' },
  { code: 'USDT', label: 'Dólar cripto' },
];

/** Monedas del widget «Guaraní hoy», en orden de consulta en Paraguay. */
const WIDGET_CURRENCIES = ['USD', 'BRL', 'ARS', 'EUR', 'UYU'];

const SHORT_NAMES: Record<string, string> = {
  USD: 'Dólar',
  BRL: 'Real',
  ARS: 'Peso argentino',
  EUR: 'Euro',
  UYU: 'Peso uruguayo',
};

type MarketTab = 'top' | 'favorites' | 'gainers' | 'losers' | 'volume';

const TAB_SORT: Record<MarketTab, AssetSort> = {
  top: '',
  favorites: '',
  gainers: 'gainers',
  losers: 'losers',
  volume: 'volume',
};

/** Secciones del inicio (anclas de la navegación superior). */
export const HOME_SECTIONS: { id: string; label: string }[] = [
  { id: 'mercado', label: 'Inicio' },
  { id: 'resumen', label: 'Resumen' },
  { id: 'cripto', label: 'Cripto' },
  { id: 'divisas', label: 'Guaraní' },
];

const SECTION_IDS = HOME_SECTIONS.map((section) => section.id);

/**
 * Inicio «Mercado» (ruta `/`): titular, widgets, tabla cripto y sección «Guaraní».
 * Los estilos viven en `app.scss` (compartidos con la cabecera, sin encapsular).
 */
@Component({
  imports: [FormsModule, RouterLink, Coin, Trend],
  selector: 'app-home',
  templateUrl: './home.html',
})
export class HomePage implements AfterViewInit, OnDestroy {
  private readonly market = inject(MarketService);
  private readonly cdr = inject(ChangeDetectorRef);
  readonly store = inject(MarketStore);
  private readonly layout = inject(Layout);
  private readonly injector = inject(Injector);

  page = 1;
  readonly pageSize = 50;
  totalAssets = 0;
  assets: Asset[] = [];
  gainers: Asset[] = [];
  losers: Asset[] = [];
  events: EventItem[] = [];
  tab: MarketTab = 'top';
  /** Activos principales (Top, página 1, sin búsqueda): titular y conversor. */
  topAssets: Asset[] = [];
  convAmount = '1000';
  convFrom = 'USD';
  convTo = 'PYG';
  /** Guaraní: pizarra de casas e histórico del BCP. */
  board: ExchangeBoard | null = null;
  boardCurrency = 'USD';
  boardLoading = false;
  boardSort: { key: BoardSortKey; dir: 1 | -1 } = { key: 'sell', dir: 1 };
  fxHistory: FXPoint[] = [];
  fxHistoryDays = 90;
  fxHistoryLoading = false;
  readonly boardCurrencies = BOARD_CURRENCIES;
  readonly historyRanges: { days: number; label: string }[] = [
    { days: 30, label: '30 d' },
    { days: 90, label: '90 d' },
    { days: 365, label: '1 año' },
  ];
  readonly tabs: { id: MarketTab; label: string }[] = [
    { id: 'top', label: 'Top' },
    { id: 'favorites', label: 'Favoritos' },
    { id: 'gainers', label: 'Subas' },
    { id: 'losers', label: 'Bajas' },
    { id: 'volume', label: 'Más volumen' },
  ];
  /** Atenúa la tabla mientras llega el listado de otra pestaña. */
  switching = false;
  /** Ya llegó la primera carga del listado (para restaurar el scroll al volver). */
  private loaded = false;
  private handledRequest = 0;
  private lastSearch = '';
  readonly formatPrice = formatPrice;
  readonly formatCompact = formatCompact;
  readonly formatShare = formatShare;
  readonly formatNumber = formatNumber;
  readonly formatCount = formatCount;
  readonly formatTime = formatTime;
  readonly currencyName = currencyName;
  readonly formatGuarani = formatGuarani;
  readonly formatDayMonth = formatDayMonth;
  readonly formatPercentValue = formatPercent;
  readonly trendClass = trendClass;
  private spyObserver?: IntersectionObserver;
  private searchHandle: number | undefined;
  private listRequest?: Subscription;
  private fxHistoryRequested = false;

  constructor() {
    // Un enlace con ancla (/#divisas, o «Mercado» desde la ficha) baja a esa sección.
    const fragment = inject(ActivatedRoute).snapshot.fragment;
    if (fragment) {
      this.layout.requestSection(fragment);
    }
    // Cada actualización del panel (manual o automática) recarga los listados.
    effect(() => {
      this.store.tick();
      untracked(() => this.loadLists());
    });
    // El buscador vive en la cabecera: filtra la tabla con una pausa de 300 ms.
    effect(() => {
      const search = this.store.search();
      untracked(() => this.onSearch(search));
    });
    // El BCP llega con el resumen compartido: con la primera tasa se carga el histórico.
    effect(() => {
      const hasBcp = !!this.store.bcp()?.items.length;
      untracked(() => {
        if (hasBcp && !this.fxHistoryRequested) {
          this.fxHistoryRequested = true;
          this.loadFxHistory();
        }
      });
    });
    // Pedidos de sección hechos desde la cabecera o la navegación inferior.
    effect(() => {
      const request = this.layout.sectionRequest();
      untracked(() => {
        // Antes de la primera carga las secciones todavía cambian de alto: lo atiende afterFirstLoad.
        if (request && request.n > this.handledRequest && this.loaded) {
          window.setTimeout(() => this.handleSectionRequest());
        }
      });
    });
  }

  /** Sin zone.js: tras cada respuesta asíncrona hay que avisarle a Angular. */
  private render(): void {
    this.cdr.markForCheck();
  }

  ngAfterViewInit(): void {
    window.setTimeout(() => this.watchSections());
  }

  ngOnDestroy(): void {
    this.layout.favoritesActive.set(false);
    this.spyObserver?.disconnect();
    this.listRequest?.unsubscribe();
    if (this.searchHandle !== undefined) {
      window.clearTimeout(this.searchHandle);
    }
  }

  get session() {
    return this.store.session();
  }

  get dashboard() {
    return this.store.dashboard();
  }

  get fxRates(): FXRate[] {
    return this.store.dashboard()?.fx ?? [];
  }

  goTo(id: string, event?: Event): void {
    this.layout.goTo(id, SECTION_IDS, event);
  }

  showFavorites(): void {
    this.selectTab('favorites');
    this.goTo('cripto');
  }

  /** Atiende un pedido de sección; «favoritos» abre esa pestaña de la tabla. */
  private handleSectionRequest(): void {
    const request = this.layout.sectionRequest();
    if (!request || request.n <= this.handledRequest) {
      return;
    }
    this.handledRequest = request.n;
    if (request.id === 'favoritos') {
      this.showFavorites();
    } else {
      this.goTo(request.id);
    }
  }

  /** Marca en la navegación la sección que ocupa el centro de la pantalla. */
  private watchSections(): void {
    if (typeof IntersectionObserver === 'undefined') {
      return;
    }
    const sections = Array.from(document.querySelectorAll<HTMLElement>('[data-spy]'));
    this.spyObserver?.disconnect();
    this.spyObserver = new IntersectionObserver(
      (entries) => {
        const visible = entries.filter((entry) => entry.isIntersecting);
        if (visible.length > 0) {
          this.layout.currentSection.set(visible[0].target.id);
        }
      },
      { rootMargin: '-35% 0px -60% 0px' },
    );
    for (const section of sections) {
      this.spyObserver.observe(section);
    }
  }

  /** Listados propios del inicio; el resumen, favoritos y BCP los trae el estado compartido. */
  loadLists(): void {
    if (!this.store.session()) {
      return;
    }
    this.listRequest?.unsubscribe();
    const tab = this.tab;
    const search = this.store.search();
    this.listRequest = forkJoin({
      assets: this.market.assets(this.page, this.pageSize, search, TAB_SORT[tab], tab === 'favorites'),
      gainers: this.market.assets(1, 3, '', 'gainers'),
      losers: this.market.assets(1, 2, '', 'losers'),
      events: this.store.session()?.is_admin ? this.market.events() : of({ items: [] as EventItem[] }),
      // La pizarra no frena al resto del inicio si su endpoint falla.
      board: this.market.exchanges(this.boardCurrency).pipe(catchError(() => of(null))),
    }).subscribe({
      next: ({ assets, gainers, losers, events, board }) => {
        if (board && board.currency === this.boardCurrency) {
          this.board = board;
        }
        this.assets = assets.items;
        this.totalAssets = assets.total;
        this.gainers = gainers.items;
        this.losers = losers.items;
        if (tab === 'top' && this.page === 1 && !search) {
          this.topAssets = assets.items.slice(0, 10);
        } else if (this.topAssets.length === 0) {
          this.market.assets(1, 10, '').subscribe((top) => {
            this.topAssets = top.items;
            this.render();
          });
        }
        this.events = events.items;
        this.switching = false;
        this.render();
        if (!this.loaded) {
          this.loaded = true;
          // Con las filas ya pintadas el alto de la página es el real.
          afterNextRender(() => this.afterFirstLoad(), { injector: this.injector });
        }
      },
      error: (error: { status?: number }) => {
        this.switching = false;
        this.store.fail(error);
        this.render();
      },
    });
  }

  /** Al volver desde la ficha de una moneda, el inicio queda donde estaba. */
  private afterFirstLoad(): void {
    const request = this.layout.sectionRequest();
    if (request && request.n > this.handledRequest) {
      this.handleSectionRequest();
    } else if (this.layout.homeScrollY > 0) {
      window.scrollTo({ top: this.layout.homeScrollY, behavior: 'auto' });
    }
    this.watchSections();
  }

  selectTab(tab: MarketTab): void {
    this.layout.favoritesActive.set(tab === 'favorites');
    if (this.tab === tab) {
      return;
    }
    this.tab = tab;
    this.page = 1;
    this.switching = true;
    this.render();
    this.loadLists();
  }

  private onSearch(value: string): void {
    if (value === this.lastSearch) {
      return;
    }
    this.lastSearch = value;
    this.page = 1;
    if (this.searchHandle !== undefined) {
      window.clearTimeout(this.searchHandle);
    }
    this.searchHandle = window.setTimeout(() => this.loadLists(), 300);
  }

  changePage(delta: number): void {
    this.page = Math.min(this.lastPage, Math.max(1, this.page + delta));
    this.loadLists();
  }

  isFavorite(asset: Asset): boolean {
    return this.store.isFavorite(asset.id);
  }

  toggleFavorite(asset: Asset): void {
    const on = this.store.toggleFavorite(asset.id);
    if (!on && this.tab === 'favorites') {
      this.assets = this.assets.filter((item) => item.id !== asset.id);
      this.totalAssets = Math.max(0, this.totalAssets - 1);
    }
  }

  sparkPath(asset: Asset): string {
    return linePath(asset.sparkline_7d ?? [], 120, 36, 3);
  }

  sparkUp(asset: Asset): boolean {
    const values = asset.sparkline_7d ?? [];
    return values.length < 2 || values[values.length - 1] >= values[0];
  }

  /** Activo del titular: el primero del ranking (normalmente Bitcoin). */
  get headlineAsset(): Asset | undefined {
    return this.topAssets[0];
  }

  get headline(): Headline | null {
    const asset = this.headlineAsset;
    return asset ? buildHeadline(asset.name, asset.change_24h, asset.change_7d) : null;
  }

  get todayLabel(): string {
    return formatLongDate();
  }

  get marketSource(): string {
    return this.store.marketSource();
  }

  get lastPage(): number {
    return Math.max(1, Math.ceil(this.totalAssets / this.pageSize));
  }

  get fearGreed(): FearGreed | undefined {
    return this.dashboard?.sync?.fear_greed;
  }

  get needle(): { x: number; y: number } {
    return gaugePoint(this.fearGreed?.value ?? 50);
  }

  get btcShare(): number {
    return this.dashboard?.summary?.btc_dominance ?? 0;
  }

  get ethShare(): number {
    return this.dashboard?.summary?.eth_dominance ?? 0;
  }

  get restShare(): number {
    return Math.max(0, 100 - this.btcShare - this.ethShare);
  }

  get movers(): Asset[] {
    return [...this.gainers, ...this.losers];
  }

  get emptyMessage(): string {
    const search = this.store.search();
    if (search) {
      return `No hay activos que coincidan con «${search}».`;
    }
    if (this.tab === 'favorites') {
      return 'Todavía no marcaste favoritos. Tocá la estrella de un activo para seguirlo acá.';
    }
    return 'Todavía no hay cotizaciones. Se cargan en la próxima sincronización.';
  }

  get fxDate(): string {
    return this.fxRates[0]?.rate_date ?? '';
  }

  // ---------------------------------------------------------------- Guaraní

  private get bcp() {
    return this.store.bcp();
  }

  private bcpRate(code: string): FXQuote | undefined {
    return this.store.bcpRate(code);
  }

  /** Filas del widget «Guaraní hoy» (BCP, guaraníes por unidad). */
  get guaraniRates(): FXQuote[] {
    const items = this.bcp?.items ?? [];
    return WIDGET_CURRENCIES.map((code) => items.find((item) => item.base === code)).filter(
      (item): item is FXQuote => !!item,
    );
  }

  shortCurrencyName(code: string): string {
    return SHORT_NAMES[code] ?? currencyName(code);
  }

  get bcpSourceLabel(): string {
    return this.bcpDate ? `Oficial BCP vía Frankfurter, ${this.bcpDate}.` : 'Oficial BCP vía Frankfurter.';
  }

  get bcpDate(): string {
    return this.store.bcpDate();
  }

  fxChange(rate: FXQuote): number {
    return changePercent(rate.rate, rate.prev_rate);
  }

  /** Tasa oficial del BCP de la moneda elegida en la pizarra (no existe para USDT). */
  get boardOfficial(): FXQuote | undefined {
    return this.bcpRate(this.boardCurrency);
  }

  get boardCurrencyLabel(): string {
    return this.boardCurrencies.find((item) => item.code === this.boardCurrency)?.label ?? this.boardCurrency;
  }

  selectBoardCurrency(code: string): void {
    if (this.boardCurrency === code) {
      return;
    }
    this.boardCurrency = code;
    this.boardLoading = true;
    this.render();
    this.market.exchanges(code).subscribe({
      next: (board) => {
        if (board.currency === this.boardCurrency) {
          this.board = board;
          this.boardLoading = false;
          this.render();
        }
      },
      error: () => {
        this.board = null;
        this.boardLoading = false;
        this.render();
      },
    });
    this.loadFxHistory();
  }

  sortBoard(key: BoardSortKey): void {
    this.boardSort =
      this.boardSort.key === key
        ? { key, dir: this.boardSort.dir === 1 ? -1 : 1 }
        : { key, dir: key === 'buy' || key === 'time' ? -1 : 1 };
  }

  ariaSort(key: BoardSortKey): 'ascending' | 'descending' | 'none' {
    if (this.boardSort.key !== key) {
      return 'none';
    }
    return this.boardSort.dir === 1 ? 'ascending' : 'descending';
  }

  /** Pizarra ordenada; los datos viejos siempre al final. */
  get boardRows(): BoardRow[] {
    const { key, dir } = this.boardSort;
    const value = (row: BoardRow): number | string => {
      switch (key) {
        case 'buy':
          return row.buy || (dir === 1 ? Infinity : -Infinity);
        case 'sell':
          return row.sell || (dir === 1 ? Infinity : -Infinity);
        case 'time':
          return row.quoted_at;
        default:
          return row.name.toLowerCase();
      }
    };
    return [...(this.board?.houses ?? [])].sort((a, b) => {
      if (a.stale !== b.stale) {
        return a.stale ? 1 : -1;
      }
      const va = value(a);
      const vb = value(b);
      return va < vb ? -dir : va > vb ? dir : a.name.localeCompare(b.name, 'es');
    });
  }

  boardSourcesLabel(): string {
    return (this.board?.sources ?? [])
      .map((source) => `${source.name} ${formatTime(source.quoted_at)}${source.stale ? ' (dato viejo)' : ''}`)
      .join(' · ');
  }

  setHistoryDays(days: number): void {
    if (this.fxHistoryDays !== days) {
      this.fxHistoryDays = days;
      this.loadFxHistory();
    }
  }

  private loadFxHistory(): void {
    const currency = this.boardCurrency;
    if (currency === 'USDT') {
      this.fxHistory = [];
      this.render();
      return;
    }
    this.fxHistoryLoading = true;
    this.market.fxHistory(currency, this.fxHistoryDays).subscribe({
      next: (result) => {
        if (result.currency === this.boardCurrency) {
          this.fxHistory = result.items;
        }
        this.fxHistoryLoading = false;
        this.render();
      },
      error: () => {
        this.fxHistory = [];
        this.fxHistoryLoading = false;
        this.render();
      },
    });
  }

  get fxHistoryPath(): string {
    return linePath(
      this.fxHistory.map((point) => point.rate),
      1000,
      200,
      8,
    );
  }

  get fxHistoryUp(): boolean {
    const points = this.fxHistory;
    return points.length < 2 || points[points.length - 1].rate >= points[0].rate;
  }

  get fxHistoryRange(): { min: number; max: number; from: string; to: string; change: number } | null {
    const points = this.fxHistory;
    if (points.length < 2) {
      return null;
    }
    const rates = points.map((point) => point.rate);
    return {
      min: Math.min(...rates),
      max: Math.max(...rates),
      from: formatDayMonth(points[0].date),
      to: formatDayMonth(points[points.length - 1].date),
      change: changePercent(points[points.length - 1].rate, points[0].rate),
    };
  }

  // -------------------------------------------------------------- Conversor

  get converterUnits(): ConverterUnit[] {
    const units: ConverterUnit[] = [{ code: 'USD', label: 'USD · Dólar', perUsd: 1 }];
    // Guaraní y monedas del BCP primero: es la fuente oficial para Paraguay.
    const usdPyg = this.bcpRate('USD')?.rate;
    if (usdPyg) {
      units.push({ code: 'PYG', label: 'PYG · Guaraní', perUsd: usdPyg });
      for (const rate of this.bcp?.items ?? []) {
        if (rate.base !== 'USD' && rate.rate > 0) {
          units.push({ code: rate.base, label: `${rate.base} · ${currencyName(rate.base)}`, perUsd: usdPyg / rate.rate });
        }
      }
    }
    for (const rate of this.fxRates) {
      if (!units.some((unit) => unit.code === rate.currency)) {
        units.push({ code: rate.currency, label: `${rate.currency} · ${currencyName(rate.currency)}`, perUsd: rate.rate });
      }
    }
    for (const asset of this.topAssets) {
      if (asset.price > 0 && !units.some((unit) => unit.code === asset.symbol)) {
        units.push({ code: asset.symbol, label: `${asset.symbol} · ${asset.name}`, perUsd: 1 / asset.price });
      }
    }
    return units;
  }

  get converterResult(): string {
    const amount = Number(this.convAmount.replace(/\./g, '').replace(',', '.'));
    const units = this.converterUnits;
    const from = units.find((unit) => unit.code === this.convFrom);
    const to = units.find((unit) => unit.code === this.convTo);
    if (!from || !to || !Number.isFinite(amount)) {
      return '—';
    }
    const result = (amount / from.perUsd) * to.perUsd;
    // Guaraníes sin decimales (DESIGN.md § 5).
    return to.code === 'PYG' ? formatCount(Math.round(result)) : formatNumber(result);
  }

  /** Fuente del conversor según las monedas elegidas. */
  get converterSource(): string {
    const codes = [this.convFrom, this.convTo];
    const parts: string[] = [];
    if (this.bcp?.items.length && codes.some((code) => code === 'PYG' || this.bcpRate(code))) {
      parts.push(`BCP ${this.bcpDate}`.trim());
    }
    if (codes.some((code) => this.topAssets.some((asset) => asset.symbol === code))) {
      parts.push(this.marketSource);
    }
    if (codes.some((code) => !this.bcpRate(code) && this.fxRates.some((rate) => rate.currency === code))) {
      parts.push('Frankfurter (BCE)');
    }
    return parts.join(' · ');
  }

  swapConverter(): void {
    [this.convFrom, this.convTo] = [this.convTo, this.convFrom];
  }

  trackAsset(_: number, asset: Asset): string {
    return asset.id;
  }

  trackFX(_: number, rate: FXRate): string {
    return rate.currency;
  }

  trackEvent(_: number, event: EventItem): number {
    return event.id;
  }
}
