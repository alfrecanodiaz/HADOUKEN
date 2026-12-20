import { ChangeDetectorRef, Component, effect, ElementRef, inject, OnDestroy, OnInit, untracked, ViewChild } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Title } from '@angular/platform-browser';
import { RouterLink } from '@angular/router';
import { Subscription } from 'rxjs';
import { Layout } from '../../layout';
import { MarketStore } from '../../market-store';
import { MarketService } from '../../market.service';
import { Coin } from '../../ui/coin';
import { Trend } from '../../ui/trend';
import {
  changePercent,
  formatChartDay,
  formatCount,
  formatDateTime,
  formatDayMonth,
  formatGuarani,
  formatMoment,
  formatMoney,
  formatNumber,
  formatPercent,
  formatPrice,
  formatQuantity,
  formatShare,
  formatSignedMoney,
  parseDecimal,
  scaledPaths,
  toLocalInput,
  trendClass,
} from '../../format';
import { Asset, Holding, Portfolio, PortfolioPoint, PortfolioTx, TxCurrency, TxSide } from '../../models';

/** Moneda en la que se muestran los montos de la cartera. */
export type PortfolioCurrency = 'USD' | 'PYG';

/** Períodos del gráfico de la cartera, en días (0 = desde la primera operación). */
export type PortfolioRange = 7 | 30 | 90 | 365 | 0;

const CURRENCY_KEY = 'hadouken.cartera.moneda';

/**
 * Cartera (ruta `/cartera`), según el tablero «Cartera» del canvas de propuestas: el
 * usuario registra compras y ventas y ve tenencias, costo promedio y resultado en
 * dólares o en guaraníes (dólar del BCP de cada fecha), con la evolución del valor.
 */
@Component({
  imports: [FormsModule, RouterLink, Coin, Trend],
  selector: 'app-portfolio',
  templateUrl: './portfolio.html',
  styleUrl: './portfolio.scss',
})
export class PortfolioPage implements OnInit, OnDestroy {
  private readonly market = inject(MarketService);
  private readonly title = inject(Title);
  private readonly cdr = inject(ChangeDetectorRef);
  private readonly layout = inject(Layout);
  readonly store = inject(MarketStore);

  data: Portfolio | null = null;
  loading = true;
  loadError = '';
  points: PortfolioPoint[] = [];
  historySource = '';
  historyLoading = false;
  range: PortfolioRange = 30;
  currency: PortfolioCurrency = 'USD';
  /** Operación con el borrado pedido, esperando la confirmación. */
  confirmDelete: number | null = null;
  deleteError = '';

  // Formulario «Agregar operación»
  side: TxSide = 'buy';
  assetQuery = '';
  selected: Asset | null = null;
  suggestions: Asset[] = [];
  searching = false;
  quantity = '';
  price = '';
  /** Moneda en la que se escribe el precio por unidad. */
  priceCurrency: TxCurrency = 'USD';
  executedAt = toLocalInput(new Date());
  note = '';
  saving = false;
  formError = '';
  formNotice = '';

  readonly ranges: { days: PortfolioRange; label: string }[] = [
    { days: 7, label: '7 d' },
    { days: 30, label: '30 d' },
    { days: 90, label: '90 d' },
    { days: 365, label: '1 año' },
    { days: 0, label: 'Todo' },
  ];
  readonly formatPrice = formatPrice;
  readonly formatQuantity = formatQuantity;
  readonly formatShare = formatShare;
  readonly formatPercent = formatPercent;
  readonly formatDateTime = formatDateTime;
  readonly formatGuarani = formatGuarani;
  readonly trendClass = trendClass;

  @ViewChild('assetInput') private assetInput?: ElementRef<HTMLInputElement>;
  private portfolioSub?: Subscription;
  private historySub?: Subscription;
  private searchSub?: Subscription;
  private searchHandle: number | undefined;
  private started = false;

  constructor() {
    // Con cada actualización del panel (cada minuto) se revalúa la cartera.
    let seen = this.store.tick();
    effect(() => {
      const tick = this.store.tick();
      untracked(() => {
        if (tick !== seen && this.started) {
          seen = tick;
          this.load();
        }
      });
    });
  }

  private render(): void {
    this.cdr.markForCheck();
  }

  ngOnInit(): void {
    this.layout.currentSection.set('cartera');
    this.title.setTitle('Mi cartera · Hadouken');
    const saved = typeof localStorage !== 'undefined' ? localStorage.getItem(CURRENCY_KEY) : null;
    if (saved === 'PYG' || saved === 'USD') {
      this.currency = saved;
    }
    window.scrollTo({ top: 0, behavior: 'auto' });
    this.started = true;
    this.load();
  }

  ngOnDestroy(): void {
    this.portfolioSub?.unsubscribe();
    this.historySub?.unsubscribe();
    this.searchSub?.unsubscribe();
    window.clearTimeout(this.searchHandle);
  }

  /** Carga la cartera y el gráfico del período elegido. */
  load(): void {
    if (!this.store.session()) {
      return;
    }
    this.portfolioSub?.unsubscribe();
    this.portfolioSub = this.market.portfolio().subscribe({
      next: (data) => {
        this.data = data;
        this.loading = false;
        this.loadError = '';
        if (!data.has_pyg && this.currency === 'PYG') {
          this.currency = 'USD';
        }
        this.render();
      },
      error: (error: { status?: number }) => {
        this.loading = false;
        if (error.status === 401) {
          this.store.fail(error);
        } else if (!this.data) {
          this.loadError = 'No se pudo cargar tu cartera. Revisá el backend y probá de nuevo.';
        }
        this.render();
      },
    });
    this.loadHistory();
  }

  private loadHistory(): void {
    const days = this.range;
    this.historyLoading = true;
    this.render();
    this.historySub?.unsubscribe();
    this.historySub = this.market.portfolioHistory(days).subscribe({
      next: (result) => {
        if (days === this.range) {
          this.points = result.items;
          this.historySource = result.source ?? '';
          this.historyLoading = false;
          this.render();
        }
      },
      error: () => {
        this.points = [];
        this.historyLoading = false;
        this.render();
      },
    });
  }

  setRange(days: PortfolioRange): void {
    if (this.range !== days) {
      this.range = days;
      this.loadHistory();
    }
  }

  setCurrency(currency: PortfolioCurrency): void {
    if (currency === 'PYG' && !this.data?.has_pyg) {
      return;
    }
    this.currency = currency;
    this.render();
    try {
      localStorage.setItem(CURRENCY_KEY, currency);
    } catch {
      // Sin almacenamiento local (modo privado): la elección dura hasta recargar.
    }
  }

  get pyg(): boolean {
    return this.currency === 'PYG';
  }

  money(usd: number, pyg: number): string {
    return formatMoney(this.pyg ? pyg : usd, this.currency);
  }

  signed(usd: number, pyg: number): string {
    return formatSignedMoney(this.pyg ? pyg : usd, this.currency);
  }

  get hasTransactions(): boolean {
    return (this.data?.transactions.length ?? 0) > 0;
  }

  get totalValue(): string {
    const t = this.data?.totals;
    return t ? this.money(t.value_usd, t.value_pyg) : '';
  }

  /** Resultado no realizado de lo que se tiene hoy, en la moneda elegida. */
  get pnl(): { text: string; pct: number } {
    const t = this.data?.totals;
    if (!t) {
      return { text: '', pct: 0 };
    }
    return this.pyg ? { text: this.signed(0, t.pnl_pyg), pct: t.pnl_pyg_pct } : { text: this.signed(t.pnl_usd, 0), pct: t.pnl_pct };
  }

  /** Cambio del día: siempre en dólares en el origen; en ₲ con el dólar de hoy. */
  get dayChange(): string {
    const t = this.data?.totals;
    if (!t) {
      return '';
    }
    return this.signed(t.day_change_usd, t.day_change_usd * (this.data?.usd_pyg ?? 0));
  }

  get realized(): string {
    const t = this.data?.totals;
    return t ? this.signed(t.realized_usd, t.realized_pyg) : '';
  }

  holdingValue(h: Holding): string {
    return this.money(h.value_usd, h.value_pyg);
  }

  holdingPnl(h: Holding): { text: string; pct: number } {
    return this.pyg ? { text: this.signed(0, h.pnl_pyg), pct: h.pnl_pyg_pct } : { text: this.signed(h.pnl_usd, 0), pct: h.pnl_pct };
  }

  holdingAvg(h: Holding): string {
    return this.pyg ? formatGuarani(h.cost_pyg / h.quantity) : formatPrice(h.avg_cost_usd);
  }

  // Gráfico

  private get valueSeries(): number[] {
    return this.points.map((p) => (this.pyg ? (p.value_pyg ?? 0) : p.value_usd));
  }

  private get costSeries(): number[] {
    return this.points.map((p) => (this.pyg ? (p.cost_pyg ?? 0) : p.cost_usd));
  }

  get chartPaths(): string[] {
    if (this.points.length < 2) {
      return ['', ''];
    }
    return scaledPaths([this.valueSeries, this.costSeries], 1000, 240, 8);
  }

  get chartStats(): { min: number; max: number; change: number; from: string; to: string } | null {
    const values = this.valueSeries;
    if (values.length < 2) {
      return null;
    }
    const moment = this.range === 7 ? formatMoment : formatChartDay;
    return {
      min: Math.min(...values),
      max: Math.max(...values),
      change: changePercent(values[values.length - 1], values[0]),
      from: moment(this.points[0].at),
      to: moment(this.points[this.points.length - 1].at),
    };
  }

  get chartUp(): boolean {
    return (this.chartStats?.change ?? 0) >= 0;
  }

  get chartLabel(): string {
    const range = this.ranges.find((r) => r.days === this.range)?.label ?? '';
    return `Evolución del valor de la cartera · ${range}`;
  }

  formatAmount(value: number): string {
    return formatMoney(value, this.currency);
  }

  get fxNote(): string {
    const data = this.data;
    if (!data) {
      return '';
    }
    if (!data.has_pyg) {
      return 'Los montos en guaraníes aparecen con la primera tasa del BCP.';
    }
    const today = `dólar oficial BCP ${formatDayMonth(data.rate_date)}: ${formatGuarani(data.usd_pyg)}`;
    return this.pyg
      ? `Valor actual con el ${today}. Las operaciones cargadas en dólares se pasan a guaraníes con el dólar del BCP de su fecha${data.pyg_approx ? ' (las anteriores a nuestro histórico, con la tasa más vieja guardada)' : ''}.`
      : `Equivale a ${formatGuarani(data.totals.value_pyg)} con el ${today}.`;
  }

  // Formulario

  setSide(side: TxSide): void {
    this.side = side;
    this.formError = '';
  }

  onAssetInput(value: string): void {
    this.assetQuery = value;
    this.formError = '';
    if (this.selected && value !== this.selected.name) {
      this.selected = null;
    }
    window.clearTimeout(this.searchHandle);
    const search = value.trim();
    if (search.length < 2) {
      this.suggestions = [];
      this.searching = false;
      return;
    }
    this.searching = true;
    this.searchHandle = window.setTimeout(() => {
      this.searchSub?.unsubscribe();
      this.searchSub = this.market.assets(1, 6, search).subscribe({
        next: (result) => {
          if (search === this.assetQuery.trim()) {
            this.suggestions = result.items;
            this.searching = false;
            this.render();
          }
        },
        error: () => {
          this.suggestions = [];
          this.searching = false;
          this.render();
        },
      });
    }, 250);
  }

  /** Elegir un activo también propone su precio actual como precio por unidad. */
  pick(asset: Asset): void {
    this.selected = asset;
    this.assetQuery = asset.name;
    this.suggestions = [];
    this.searching = false;
    if (!this.price || !Number.isFinite(parseDecimal(this.price))) {
      this.price = this.priceText(asset.price);
    }
  }

  /** Precio en dólares escrito en la moneda elegida para el formulario. */
  private priceText(usd: number): string {
    const rate = this.data?.usd_pyg ?? 0;
    if (this.priceCurrency === 'PYG' && rate) {
      return formatCount(Math.round(usd * rate));
    }
    return formatNumber(usd, 8);
  }

  /** Cambia la moneda del precio y convierte lo escrito con el dólar del BCP de hoy. */
  setPriceCurrency(currency: TxCurrency): void {
    const rate = this.data?.usd_pyg ?? 0;
    if (currency === this.priceCurrency || (currency === 'PYG' && !rate)) {
      return;
    }
    const value = parseDecimal(this.price) * (currency === 'PYG' ? rate : 1);
    this.priceCurrency = currency;
    if (Number.isFinite(value)) {
      // A dólares se dejan 6 cifras significativas: alcanza y no arrastra el redondeo del guaraní.
      this.price = currency === 'PYG' ? formatCount(Math.round(value)) : formatNumber(Number((value / rate).toPrecision(6)), 8);
    }
    this.formError = '';
    this.render();
  }

  /** Atajo desde una tenencia: prepara una venta de ese activo. */
  sellFrom(h: Holding): void {
    this.side = 'sell';
    this.selected = { id: h.asset_id, symbol: h.symbol, name: h.name, image: h.image, price: h.price } as Asset;
    this.assetQuery = h.name;
    this.quantity = formatQuantity(h.quantity);
    this.price = this.priceText(h.price);
    this.executedAt = toLocalInput(new Date());
    this.formError = '';
    this.formNotice = '';
    this.focusForm();
  }

  useCurrentPrice(): void {
    if (this.selected) {
      this.price = this.priceText(this.selected.price);
    }
  }

  focusForm(): void {
    const form = document.getElementById('nueva-operacion');
    form?.scrollIntoView({ behavior: this.layout.reducedMotion ? 'auto' : 'smooth', block: 'start' });
    this.assetInput?.nativeElement.focus({ preventScroll: true });
  }

  get maxDate(): string {
    return toLocalInput(new Date());
  }

  /** Total de la operación que se está cargando, en USD y en ₲. */
  get formTotal(): string {
    const qty = parseDecimal(this.quantity);
    const price = parseDecimal(this.price);
    if (!Number.isFinite(qty) || !Number.isFinite(price)) {
      return '';
    }
    const total = qty * price;
    const rate = this.data?.usd_pyg ?? 0;
    if (this.priceCurrency === 'PYG') {
      return rate ? `${formatGuarani(Math.round(total))} ≈ ${formatMoney(total / rate, 'USD')}` : formatGuarani(Math.round(total));
    }
    return rate ? `${formatMoney(total, 'USD')} ≈ ${formatGuarani(Math.round(total * rate))}` : formatMoney(total, 'USD');
  }

  /** Precio o total de una operación en su moneda. */
  txMoney(value: number, currency: TxCurrency): string {
    return currency === 'PYG' ? formatGuarani(Math.round(value)) : formatPrice(value);
  }

  /** Tenencia actual del activo elegido (para ventas). */
  get selectedHolding(): Holding | undefined {
    return this.data?.holdings.find((h) => h.asset_id === this.selected?.id);
  }

  save(): void {
    this.formError = '';
    this.formNotice = '';
    const qty = parseDecimal(this.quantity);
    const price = parseDecimal(this.price);
    const at = new Date(this.executedAt);
    if (!this.selected) {
      this.formError = 'Elegí un activo de la lista.';
    } else if (!(qty > 0)) {
      this.formError = 'Revisá la cantidad: tiene que ser mayor que cero.';
    } else if (!(price >= 0)) {
      this.formError = 'Revisá el precio por unidad.';
    } else if (Number.isNaN(at.getTime())) {
      this.formError = 'Revisá la fecha de la operación.';
    }
    if (this.formError || !this.selected) {
      return;
    }
    const asset = this.selected;
    const side = this.side;
    this.saving = true;
    this.market
      .addPortfolioTx({
        asset_id: asset.id,
        side,
        quantity: qty,
        price,
        currency: this.priceCurrency,
        executed_at: at.toISOString(),
        note: this.note.trim(),
      })
      .subscribe({
        next: () => {
          this.saving = false;
          this.formNotice = `${side === 'buy' ? 'Compra' : 'Venta'} de ${formatQuantity(qty)} ${asset.symbol} guardada.`;
          this.selected = null;
          this.assetQuery = '';
          this.quantity = '';
          this.price = '';
          this.note = '';
          this.executedAt = toLocalInput(new Date());
          this.load();
        },
        error: (error: { status?: number; error?: { error?: string } }) => {
          this.saving = false;
          if (error.status === 401) {
            this.store.fail(error);
          }
          this.formError = error.error?.error ? `${error.error.error}.` : 'No se pudo guardar la operación. Probá de nuevo.';
          this.render();
        },
      });
  }

  askDelete(tx: PortfolioTx): void {
    this.confirmDelete = tx.id;
    this.deleteError = '';
  }

  cancelDelete(): void {
    this.confirmDelete = null;
  }

  remove(tx: PortfolioTx): void {
    this.market.deletePortfolioTx(tx.id).subscribe({
      next: () => {
        this.confirmDelete = null;
        this.deleteError = '';
        this.load();
      },
      error: (error: { status?: number; error?: { error?: string } }) => {
        if (error.status === 401) {
          this.store.fail(error);
        }
        this.confirmDelete = null;
        this.deleteError = error.error?.error ? `${error.error.error}.` : 'No se pudo borrar la operación.';
        this.render();
      },
    });
  }
}
