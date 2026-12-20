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
import { AlertForm } from '../../ui/alert-form/alert-form';
import { alertDetail, describeCondition } from '../../alert-text';
import {
  changePercent,
  formatCompact,
  formatChartDay,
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
import { AlertChannels, Asset, BackfillState, HistoryPoint, PriceAlert } from '../../models';

/**
 * Períodos del gráfico, en horas. El historial es escalonado (docs/PLAN.md § 3): un
 * punto por minuto las últimas 24 h, uno por hora hasta 90 días y uno por día después.
 */
export type ChartRange = 24 | 168 | 720 | 2160 | 8760;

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
  imports: [FormsModule, RouterLink, Coin, Trend, AlertForm],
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
  historySource = '';
  backfill: BackfillState = '';
  range: ChartRange = 24;
  amount = '1';
  /** Alertas de esta moneda y canales de la cuenta (solo si el servidor tiene alertas). */
  assetAlerts: PriceAlert[] = [];
  alertChannels: AlertChannels | null = null;
  readonly describeCondition = describeCondition;
  readonly alertDetail = alertDetail;
  readonly ranges: { hours: ChartRange; label: string }[] = [
    { hours: 24, label: '24 h' },
    { hours: 168, label: '7 d' },
    { hours: 720, label: '30 d' },
    { hours: 2160, label: '90 d' },
    { hours: 8760, label: '1 año' },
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
  private alertsSub?: Subscription;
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
    // La configuración del servidor llega después: al saber que hay alertas, se cargan.
    effect(() => {
      if (this.store.alertsEnabled()) {
        untracked(() => this.loadAlerts());
      }
    });
  }

  loadAlerts(): void {
    if (!this.store.alertsEnabled() || !this.id) {
      return;
    }
    const id = this.id;
    this.alertsSub?.unsubscribe();
    this.alertsSub = this.market.alerts().subscribe({
      next: (list) => {
        if (id === this.id) {
          this.assetAlerts = list.items.filter((a) => a.target_kind === 'asset' && a.target === id);
          this.alertChannels = list.channels;
          this.render();
        }
      },
      error: () => undefined,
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
      this.historySource = '';
      this.backfill = '';
      this.range = 24;
      this.amount = '1';
      this.started = true;
      window.scrollTo({ top: 0, behavior: 'auto' });
      this.load(true);
      this.assetAlerts = [];
      this.loadAlerts();
    });
  }

  ngOnDestroy(): void {
    this.routeSub?.unsubscribe();
    this.assetSub?.unsubscribe();
    this.historySub?.unsubscribe();
    this.alertsSub?.unsubscribe();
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
          this.historySource = result.source ?? '';
          this.backfill = result.backfill ?? '';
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
      // En rangos de un mes o más alcanza con el día.
      const moment = this.range >= 720 ? formatChartDay : formatMoment;
      return {
        values: this.history.map((point) => point.price),
        from: moment(this.history[0].at),
        to: moment(this.history[this.history.length - 1].at),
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
      ? `Historial de ${this.historySource || 'Hadouken'}, ${this.resolution} · Precio actual: ${source}`
      : `Tendencia de 7 días del proveedor · ${source}. El historial propio se completa con cada sincronización.`;
  }

  /** Cada cuánto hay un punto en el período elegido. */
  get resolution(): string {
    if (this.range <= 24) {
      return 'una cotización por minuto';
    }
    return this.range <= 2160
      ? 'una cotización por hora (por minuto en las últimas 24\u00a0h)'
      : 'una cotización por día (por hora en los últimos 90 días)';
  }

  /**
   * Aviso mientras se carga el último año de esta moneda, solo en los períodos que lo
   * necesitan y si la serie todavía no cubre el período.
   */
  get backfillNote(): string {
    if (this.backfill !== 'requested' || this.range < 720) {
      return '';
    }
    const first = this.history[0]?.at;
    const covered = first && Date.now() - new Date(first).getTime() > this.range * 3600_000 * 0.9;
    return covered ? '' : 'Estamos cargando el historial del último año de esta moneda. Puede tardar unos minutos.';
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
