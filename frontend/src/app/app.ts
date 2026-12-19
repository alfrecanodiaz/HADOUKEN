import { CommonModule, NgTemplateOutlet } from '@angular/common';
import {
  AfterViewInit,
  ChangeDetectorRef,
  Component,
  ElementRef,
  HostListener,
  OnDestroy,
  OnInit,
  ViewChild,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { catchError, forkJoin, of, Subscription } from 'rxjs';
import { MarketService } from './market.service';
import {
  buildHeadline,
  changePercent,
  currencyName,
  formatDayMonth,
  formatGuarani,
  formatAbsPercent,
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
  trendDirection,
} from './format';
import {
  Asset,
  AssetSort,
  BoardRow,
  Dashboard,
  EventItem,
  ExchangeBoard,
  FearGreed,
  FXList,
  FXPoint,
  FXQuote,
  FXRate,
  HistoryPoint,
  Session,
} from './models';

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

@Component({
  imports: [CommonModule, NgTemplateOutlet, FormsModule],
  selector: 'app-root',
  styleUrl: './app.scss',
  templateUrl: './app.html',
})
export class App implements OnInit, AfterViewInit, OnDestroy {
  authenticated = false;
  loading = true;
  refreshing = false;
  loginError = '';
  dashboardError = '';
  authMode: 'login' | 'signup' = 'login';
  signupEnabled = false;
  username = '';
  password = '';
  session: Session | null = null;
  search = '';
  page = 1;
  readonly pageSize = 50;
  totalAssets = 0;
  assets: Asset[] = [];
  gainers: Asset[] = [];
  losers: Asset[] = [];
  favoriteIds = new Set<string>();
  fxRates: FXRate[] = [];
  events: EventItem[] = [];
  dashboard: Dashboard | null = null;
  tab: MarketTab = 'top';
  expandedId: string | null = null;
  history: HistoryPoint[] = [];
  /** Activos principales (Top, página 1, sin búsqueda): titular y conversor. */
  topAssets: Asset[] = [];
  convAmount = '1000';
  convFrom = 'USD';
  convTo = 'PYG';
  /** Guaraní: tipo de cambio oficial del BCP, pizarra de casas e histórico. */
  bcp: FXList | null = null;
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
  /** Secciones de la navegación superior (scroll suave + sección actual marcada). */
  readonly navLinks: { id: string; label: string }[] = [
    { id: 'mercado', label: 'Inicio' },
    { id: 'resumen', label: 'Resumen' },
    { id: 'cripto', label: 'Cripto' },
    { id: 'divisas', label: 'Guaraní' },
  ];
  currentSection = 'mercado';
  /** La barra superior se esconde al bajar y reaparece al subir (como en los sitios de mercado). */
  headerHidden = false;
  headerHeight = 108;
  showToTop = false;
  /** Atenúa la tabla mientras llega el listado de otra pestaña. */
  switching = false;
  readonly formatPrice = formatPrice;
  readonly formatCompact = formatCompact;
  readonly formatPercent = formatPercent;
  readonly formatAbsPercent = formatAbsPercent;
  readonly formatShare = formatShare;
  readonly formatNumber = formatNumber;
  readonly formatCount = formatCount;
  readonly formatTime = formatTime;
  readonly trendDirection = trendDirection;
  readonly currencyName = currencyName;
  readonly formatGuarani = formatGuarani;
  readonly formatDayMonth = formatDayMonth;
  readonly formatPercentValue = formatPercent;
  readonly trendClass = trendClass;
  @ViewChild('searchInput') private searchInput?: ElementRef<HTMLInputElement>;
  @ViewChild('siteHeader') private set siteHeader(ref: ElementRef<HTMLElement> | undefined) {
    this.headerObserver?.disconnect();
    if (!ref || typeof ResizeObserver === 'undefined') {
      return;
    }
    this.headerObserver = new ResizeObserver(() => {
      const height = Math.round(ref.nativeElement.offsetHeight);
      if (height && height !== this.headerHeight) {
        this.headerHeight = height;
        this.render();
      }
    });
    this.headerObserver.observe(ref.nativeElement);
  }
  private headerObserver?: ResizeObserver;
  private spyObserver?: IntersectionObserver;
  private lastScrollY = 0;
  private scrollFrame = 0;
  private flashHandle: number | undefined;
  private pollHandle: number | undefined;
  private searchHandle: number | undefined;
  private activeRequest?: Subscription;

  constructor(
    private readonly market: MarketService,
    private readonly cdr: ChangeDetectorRef,
  ) {}

  /**
   * La app corre sin zone.js (zoneless, default de Angular 21+): los cambios
   * hechos dentro de callbacks HTTP o timers no se pintan solos. Hay que
   * avisarle a Angular después de cada actualización asíncrona.
   */
  private render(): void {
    this.cdr.markForCheck();
  }

  ngOnInit(): void {
    this.market.config().subscribe({
      next: (config) => {
        this.signupEnabled = config.signup_enabled;
        this.render();
      },
      error: () => undefined,
    });
    this.market.session().subscribe({
      next: (session) => this.openDashboard(session),
      error: () => {
        this.loading = false;
        this.authenticated = false;
        this.render();
      },
    });
  }

  ngAfterViewInit(): void {
    this.lastScrollY = window.scrollY;
  }

  ngOnDestroy(): void {
    this.headerObserver?.disconnect();
    this.spyObserver?.disconnect();
    cancelAnimationFrame(this.scrollFrame);
    if (this.pollHandle !== undefined) {
      window.clearInterval(this.pollHandle);
    }
    if (this.searchHandle !== undefined) {
      window.clearTimeout(this.searchHandle);
    }
    this.activeRequest?.unsubscribe();
  }

  private get reducedMotion(): boolean {
    return typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;
  }

  @HostListener('window:scroll')
  onScroll(): void {
    if (this.scrollFrame) {
      return;
    }
    this.scrollFrame = requestAnimationFrame(() => {
      this.scrollFrame = 0;
      const y = window.scrollY;
      const delta = y - this.lastScrollY;
      let hidden = this.headerHidden;
      if (y < this.headerHeight) {
        hidden = false;
      } else if (delta > 6) {
        hidden = true;
      } else if (delta < -6) {
        hidden = false;
      }
      if (Math.abs(delta) > 6 || y < this.headerHeight) {
        this.lastScrollY = y;
      }
      const toTop = y > 700;
      if (hidden !== this.headerHidden || toTop !== this.showToTop) {
        this.headerHidden = hidden;
        this.showToTop = toTop;
        this.render();
      }
    });
  }

  /**
   * Desplazamiento suave hacia una sección. Si se va hacia arriba la barra reaparece,
   * así que se deja su alto de margen; hacia abajo se esconde y alcanza un margen chico.
   */
  goTo(id: string, event?: Event): void {
    const target = document.getElementById(id);
    if (!target) {
      return;
    }
    event?.preventDefault();
    const top = target.getBoundingClientRect().top + window.scrollY;
    const goingUp = top < window.scrollY;
    const offset = goingUp ? this.headerHeight + 16 : 16;
    window.scrollTo({ top: Math.max(0, top - offset), behavior: this.reducedMotion ? 'auto' : 'smooth' });
    history.replaceState(null, '', `#${id}`);
    this.currentSection = this.navLinks.some((link) => link.id === id) ? id : this.currentSection;
    target.classList.remove('is-target');
    void target.offsetWidth;
    target.classList.add('is-target');
    if (this.flashHandle !== undefined) {
      window.clearTimeout(this.flashHandle);
    }
    this.flashHandle = window.setTimeout(() => target.classList.remove('is-target'), 1400);
  }

  scrollToTop(): void {
    window.scrollTo({ top: 0, behavior: this.reducedMotion ? 'auto' : 'smooth' });
  }

  showFavorites(): void {
    this.selectTab('favorites');
    this.goTo('cripto');
  }

  /** Marca en la navegación la sección que ocupa el centro de la pantalla. */
  private watchSections(): void {
    if (typeof IntersectionObserver === 'undefined') {
      return;
    }
    const sections = Array.from(document.querySelectorAll<HTMLElement>('[data-spy]'));
    if (sections.length === 0 || (this.spyObserver && sections.every((el) => el.dataset['spyOn'] === '1'))) {
      return;
    }
    this.spyObserver?.disconnect();
    this.spyObserver = new IntersectionObserver(
      (entries) => {
        const visible = entries.filter((entry) => entry.isIntersecting);
        if (visible.length > 0 && visible[0].target.id !== this.currentSection) {
          this.currentSection = visible[0].target.id;
          this.render();
        }
      },
      { rootMargin: '-35% 0px -60% 0px' },
    );
    for (const section of sections) {
      section.dataset['spyOn'] = '1';
      this.spyObserver.observe(section);
    }
  }

  /** Atajo «/» para ir al buscador, como en los sitios de mercado. */
  @HostListener('document:keydown', ['$event'])
  onKeydown(event: KeyboardEvent): void {
    const target = event.target as HTMLElement | null;
    const typing = target && ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName);
    if (event.key === '/' && !typing && this.searchInput) {
      event.preventDefault();
      this.searchInput.nativeElement.focus();
    }
  }

  setAuthMode(mode: 'login' | 'signup'): void {
    this.authMode = mode;
    this.loginError = '';
  }

  login(): void {
    this.loginError = '';
    this.loading = true;
    const request =
      this.authMode === 'signup'
        ? this.market.register(this.username.trim(), this.password)
        : this.market.login(this.username.trim(), this.password);
    request.subscribe({
      next: (session) => {
        this.password = '';
        this.openDashboard(session);
      },
      error: (error: { status?: number; error?: { error?: string } }) => {
        this.loading = false;
        if (this.authMode === 'signup') {
          this.loginError = error.error?.error ?? 'No se pudo crear la cuenta.';
        } else {
          this.loginError =
            error.status === 429
              ? 'Demasiados intentos. Esperá un minuto y probá de nuevo.'
              : 'Usuario, correo o contraseña incorrectos.';
        }
        this.render();
      },
    });
  }

  logout(): void {
    this.market.logout().subscribe({
      next: () => this.closeDashboard(),
      error: () => this.closeDashboard(),
    });
  }

  openDashboard(session: Session | null = null): void {
    this.session = session ?? { username: this.username, is_admin: false };
    this.authenticated = true;
    this.loading = false;
    this.render();
    this.refresh();
    if (this.pollHandle === undefined) {
      this.pollHandle = window.setInterval(() => this.refresh(), 60_000);
    }
  }

  closeDashboard(): void {
    this.authenticated = false;
    this.loading = false;
    this.session = null;
    this.dashboard = null;
    this.assets = [];
    this.gainers = [];
    this.losers = [];
    this.events = [];
    this.fxRates = [];
    this.bcp = null;
    this.board = null;
    this.fxHistory = [];
    this.favoriteIds = new Set();
    this.expandedId = null;
    this.history = [];
    this.spyObserver?.disconnect();
    this.spyObserver = undefined;
    this.headerHidden = false;
    this.showToTop = false;
    if (this.pollHandle !== undefined) {
      window.clearInterval(this.pollHandle);
      this.pollHandle = undefined;
    }
    this.render();
  }

  refresh(): void {
    if (this.refreshing) {
      return;
    }
    this.refreshing = true;
    this.dashboardError = '';
    this.render();
    const tab = this.tab;
    this.activeRequest = forkJoin({
      dashboard: this.market.dashboard(),
      assets: this.market.assets(this.page, this.pageSize, this.search, TAB_SORT[tab], tab === 'favorites'),
      gainers: this.market.assets(1, 3, '', 'gainers'),
      losers: this.market.assets(1, 2, '', 'losers'),
      favorites: this.market.favorites(),
      events: this.session?.is_admin ? this.market.events() : of({ items: [] as EventItem[] }),
      // El guaraní no frena al resto del panel si su endpoint falla.
      bcp: this.market.fx().pipe(catchError(() => of(null))),
      board: this.market.exchanges(this.boardCurrency).pipe(catchError(() => of(null))),
    }).subscribe({
      next: ({ dashboard, assets, gainers, losers, favorites, events, bcp, board }) => {
        this.dashboard = dashboard;
        this.fxRates = dashboard.fx;
        const firstBcp = !this.bcp?.items.length && !!bcp?.items.length;
        this.bcp = bcp ?? this.bcp;
        if (board && board.currency === this.boardCurrency) {
          this.board = board;
        }
        if (firstBcp) {
          this.loadFxHistory();
        }
        this.assets = assets.items;
        this.totalAssets = assets.total;
        this.gainers = gainers.items;
        this.losers = losers.items;
        this.favoriteIds = new Set(favorites.items);
        if (tab === 'top' && this.page === 1 && !this.search) {
          this.topAssets = assets.items.slice(0, 10);
        } else if (this.topAssets.length === 0) {
          this.market.assets(1, 10, '').subscribe((top) => {
            this.topAssets = top.items;
            this.render();
          });
        }
        this.events = events.items;
        this.refreshing = false;
        this.switching = false;
        this.loading = false;
        this.render();
        window.setTimeout(() => this.watchSections());
      },
      error: (error: { status?: number }) => {
        this.refreshing = false;
        this.switching = false;
        this.loading = false;
        if (error.status === 401) {
          this.closeDashboard();
          return;
        }
        this.dashboardError = 'No se pudo actualizar el panel. Revisá el backend.';
        this.render();
      },
    });
  }

  selectTab(tab: MarketTab): void {
    if (this.tab === tab) {
      return;
    }
    this.tab = tab;
    this.page = 1;
    this.expandedId = null;
    this.switching = true;
    this.activeRequest?.unsubscribe();
    this.refreshing = false;
    this.refresh();
  }

  onSearch(value: string): void {
    this.search = value;
    this.page = 1;
    if (this.searchHandle !== undefined) {
      window.clearTimeout(this.searchHandle);
    }
    this.searchHandle = window.setTimeout(() => this.refresh(), 300);
  }

  changePage(delta: number): void {
    this.page = Math.min(this.lastPage, Math.max(1, this.page + delta));
    this.refresh();
  }

  isFavorite(asset: Asset): boolean {
    return this.favoriteIds.has(asset.id);
  }

  toggleFavorite(asset: Asset, event?: Event): void {
    event?.stopPropagation();
    const on = !this.isFavorite(asset);
    const next = new Set(this.favoriteIds);
    if (on) {
      next.add(asset.id);
    } else {
      next.delete(asset.id);
    }
    this.favoriteIds = next;
    if (!on && this.tab === 'favorites') {
      this.assets = this.assets.filter((item) => item.id !== asset.id);
      this.totalAssets = Math.max(0, this.totalAssets - 1);
    }
    this.render();
    this.market.setFavorite(asset.id, on).subscribe({
      error: () => {
        this.dashboardError = 'No se pudo guardar el favorito. Probá de nuevo.';
        this.refresh();
      },
    });
  }

  toggleExpand(asset: Asset): void {
    if (this.expandedId === asset.id) {
      this.expandedId = null;
      return;
    }
    this.expandedId = asset.id;
    this.history = [];
    this.market.history(asset.id, 24).subscribe({
      next: (result) => {
        if (this.expandedId === asset.id) {
          this.history = result.items;
          this.render();
        }
      },
      error: () => {
        this.history = [];
        this.render();
      },
    });
  }

  chartValues(asset: Asset): number[] {
    return this.history.length > 1 ? this.history.map((point) => point.price) : (asset.sparkline_7d ?? []);
  }

  chartSource(): string {
    return this.history.length > 1 ? 'Historial local · últimas 24 h' : 'Tendencia del proveedor · 7 días';
  }

  chartPath(asset: Asset): string {
    return linePath(this.chartValues(asset), 1000, 200, 8);
  }

  chartUp(asset: Asset): boolean {
    const values = this.chartValues(asset);
    return values.length < 2 || values[values.length - 1] >= values[0];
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
    return this.dashboard?.sync?.market_source || 'CoinGecko';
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

  get accountLabel(): string {
    const name = this.session?.username ?? '';
    return name.includes('@') ? name.slice(0, 2).toUpperCase() : name.slice(0, 3).toUpperCase();
  }

  get emptyMessage(): string {
    if (this.search) {
      return `No hay activos que coincidan con «${this.search}».`;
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

  private bcpRate(code: string): FXQuote | undefined {
    return this.bcp?.items.find((item) => item.base === code);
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
    return formatDayMonth(this.bcp?.rate_date);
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
