import { ChangeDetectorRef, Component, effect, inject, OnDestroy, OnInit, untracked } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Title } from '@angular/platform-browser';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { Subscription } from 'rxjs';
import { Layout } from '../../layout';
import { MarketStore } from '../../market-store';
import { MarketService } from '../../market.service';
import { Coin } from '../../ui/coin';
import { Trend } from '../../ui/trend';
import {
  changePercent,
  formatCompact,
  formatCount,
  formatGuarani,
  formatMoment,
  formatNumber,
  formatPercent,
  formatPrice,
  formatTime,
  linePath,
  trendClass,
} from '../../format';
import { Asset, HistoryPoint } from '../../models';

/** Períodos del gráfico. El historial propio guarda 14 días (HISTORY_RETENTION_DAYS). */
export type ChartRange = 24 | 168 | 336;

interface ChartSeries {
  values: number[];
  from: string;
  to: string;
  /** Historial propio (una cotización por minuto) o tendencia de 7 días del proveedor. */
  own: boolean;
}

/**
 * Ficha de una moneda (ruta `/moneda/:id`), según el tablero «Detalle» del canvas de
 * propuestas: precio con su equivalente en guaraníes, gráfico con períodos, cifras,
 * rango de 24 h, conversor y variaciones. Solo datos que el backend ya guarda.
 */
@Component({
  imports: [FormsModule, RouterLink, Coin, Trend],
  selector: 'app-asset',
  templateUrl: './asset.html',
  styleUrl: './asset.scss',
})
export class AssetPage implements OnInit, OnDestroy {
  private readonly market = inject(MarketService);
  private readonly route = inject(ActivatedRoute);
  private readonly title = inject(Title);
  private readonly cdr = inject(ChangeDetectorRef);
  private readonly layout = inject(Layout);
  readonly store = inject(MarketStore);

  id = '';
  asset: Asset | null = null;
  loading = true;
  notFound = false;
  loadError = '';
  history: HistoryPoint[] = [];
  historyLoading = false;
  range: ChartRange = 24;
  amount = '1';
  readonly ranges: { hours: ChartRange; label: string }[] = [
    { hours: 24, label: '24 h' },
    { hours: 168, label: '7 d' },
    { hours: 336, label: '14 d' },
  ];
  readonly formatPrice = formatPrice;
  readonly formatCompact = formatCompact;
  readonly formatGuarani = formatGuarani;
  readonly formatPercent = formatPercent;
  readonly formatTime = formatTime;
  readonly trendClass = trendClass;
  private routeSub?: Subscription;
  private assetSub?: Subscription;
  private historySub?: Subscription;
  private started = false;

  constructor() {
    // Con cada actualización del panel (cada minuto) se refrescan precio y gráfico.
    // La primera vuelta del effect se ignora: esa carga la hace la ruta.
    let seen = this.store.tick();
    effect(() => {
      const tick = this.store.tick();
      untracked(() => {
        if (tick !== seen && this.started) {
          seen = tick;
          this.load(false);
        }
      });
    });
  }

  private render(): void {
    this.cdr.markForCheck();
  }

  ngOnInit(): void {
    this.layout.currentSection.set('cripto');
    this.routeSub = this.route.paramMap.subscribe((params) => {
      this.id = params.get('id') ?? '';
      this.asset = null;
      this.history = [];
      this.range = 24;
      this.amount = '1';
      this.started = true;
      window.scrollTo({ top: 0, behavior: 'auto' });
      this.load(true);
    });
  }

  ngOnDestroy(): void {
    this.routeSub?.unsubscribe();
    this.assetSub?.unsubscribe();
    this.historySub?.unsubscribe();
  }

  /** Carga el activo y el historial del período elegido. */
  private load(first: boolean): void {
    if (!this.id || !this.store.session()) {
      return;
    }
    const id = this.id;
    if (first) {
      this.loading = true;
      this.notFound = false;
      this.loadError = '';
      this.render();
    }
    this.assetSub?.unsubscribe();
    this.assetSub = this.market.asset(id).subscribe({
      next: (asset) => {
        if (id !== this.id) {
          return;
        }
        this.asset = asset;
        this.loading = false;
        this.notFound = false;
        this.loadError = '';
        this.title.setTitle(`${asset.name} (${asset.symbol}) · Hadouken`);
        this.render();
      },
      error: (error: { status?: number }) => {
        this.loading = false;
        if (error.status === 404) {
          this.notFound = true;
          this.title.setTitle('Moneda no encontrada · Hadouken');
        } else if (error.status === 401) {
          this.store.fail(error);
        } else if (!this.asset) {
          this.loadError = 'No se pudo cargar esta moneda. Revisá el backend y probá de nuevo.';
        }
        this.render();
      },
    });
    this.loadHistory();
  }

  setRange(hours: ChartRange): void {
    if (this.range !== hours) {
      this.range = hours;
      this.loadHistory();
    }
  }

  private loadHistory(): void {
    const id = this.id;
    const hours = this.range;
    this.historyLoading = true;
    this.render();
    this.historySub?.unsubscribe();
    this.historySub = this.market.history(id, hours).subscribe({
      next: (result) => {
        if (id === this.id && hours === this.range) {
          this.history = result.items;
          this.historyLoading = false;
          this.render();
        }
      },
      error: () => {
        this.history = [];
        this.historyLoading = false;
        this.render();
      },
    });
  }

  get isFavorite(): boolean {
    return !!this.asset && this.store.isFavorite(this.asset.id);
  }

  toggleFavorite(): void {
    if (this.asset) {
      this.store.toggleFavorite(this.asset.id);
    }
  }

  get rangeLabel(): string {
    return this.ranges.find((item) => item.hours === this.range)?.label ?? '';
  }

  /**
   * Serie del gráfico: el historial propio del período; si todavía no hay al menos dos
   * cotizaciones, la tendencia de 7 días que manda el proveedor (sin fechas exactas).
   */
  get series(): ChartSeries | null {
    if (this.history.length > 1) {
      return {
        values: this.history.map((point) => point.price),
        from: formatMoment(this.history[0].at),
        to: formatMoment(this.history[this.history.length - 1].at),
        own: true,
      };
    }
    const spark = this.asset?.sparkline_7d ?? [];
    if (!this.historyLoading && spark.length > 1) {
      return { values: spark, from: '', to: '', own: false };
    }
    return null;
  }

  get chartPath(): string {
    return linePath(this.series?.values ?? [], 1000, 240, 8);
  }

  get chartStats(): { min: number; max: number; change: number } | null {
    const values = this.series?.values ?? [];
    if (values.length < 2) {
      return null;
    }
    return {
      min: Math.min(...values),
      max: Math.max(...values),
      change: changePercent(values[values.length - 1], values[0]),
    };
  }

  get chartUp(): boolean {
    return (this.chartStats?.change ?? 0) >= 0;
  }

  get chartSource(): string {
    const source = this.store.marketSource();
    if (!this.series) {
      return source;
    }
    return this.series.own
      ? `Historial de Hadouken, una cotización por minuto · ${source}`
      : `Tendencia de 7 días del proveedor · ${source}. El historial propio se completa con cada sincronización.`;
  }

  /** Posición del precio dentro del rango de 24 h, de 0 a 100. */
  get rangePosition(): number {
    const asset = this.asset;
    if (!asset || !(asset.high_24h > asset.low_24h)) {
      return 50;
    }
    const position = ((asset.price - asset.low_24h) / (asset.high_24h - asset.low_24h)) * 100;
    return Math.min(100, Math.max(0, position));
  }

  /** Dólares por guaraní según el BCP (no hay tasa si el BCP todavía no cargó). */
  get usdPyg(): number {
    return this.store.bcpRate('USD')?.rate ?? 0;
  }

  get priceInGuarani(): string {
    return this.asset && this.usdPyg ? formatGuarani(this.asset.price * this.usdPyg) : '';
  }

  private get parsedAmount(): number {
    const value = Number(this.amount.replace(/\./g, '').replace(',', '.'));
    return Number.isFinite(value) && value >= 0 ? value : NaN;
  }

  get amountUsd(): string {
    const amount = this.parsedAmount;
    return this.asset && Number.isFinite(amount) ? formatNumber(amount * this.asset.price, 2) : '—';
  }

  get amountPyg(): string {
    const amount = this.parsedAmount;
    if (!this.asset || !Number.isFinite(amount) || !this.usdPyg) {
      return '—';
    }
    // Guaraníes sin decimales (DESIGN.md § 5).
    return formatCount(Math.round(amount * this.asset.price * this.usdPyg));
  }
}
