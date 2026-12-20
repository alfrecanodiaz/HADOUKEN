import { computed, inject, Injectable, signal } from '@angular/core';
import { catchError, forkJoin, of, Subscription } from 'rxjs';
import { MarketService } from './market.service';
import { formatDayMonth } from './format';
import { AlertServerChannels, Dashboard, FXList, FXQuote, Session } from './models';

/**
 * Estado compartido entre la cabecera y las páginas (inicio y ficha de cada moneda):
 * sesión, resumen del mercado, favoritos y tipo de cambio del BCP. Usa signals, así que
 * las vistas se actualizan solas sin zone.js. Cada página carga además sus propios datos
 * cuando cambia `tick` (una actualización manual o la automática de cada minuto).
 */
@Injectable({ providedIn: 'root' })
export class MarketStore {
  private readonly market = inject(MarketService);
  private request?: Subscription;
  private pollHandle: number | undefined;

  readonly session = signal<Session | null>(null);
  readonly dashboard = signal<Dashboard | null>(null);
  readonly favoriteIds = signal<ReadonlySet<string>>(new Set());
  readonly bcp = signal<FXList | null>(null);
  readonly refreshing = signal(false);
  readonly error = signal('');
  /** Texto del buscador de la cabecera; lo usa la tabla del inicio. */
  readonly search = signal('');
  /** Sube con cada actualización: las páginas recargan sus datos al verlo cambiar. */
  readonly tick = signal(0);
  /** Canales de alertas del servidor (GET /config). Sin ninguno, las alertas no se muestran. */
  readonly alertServer = signal<AlertServerChannels>({ push: false, telegram: false });
  readonly alertsEnabled = computed(() => this.alertServer().push || this.alertServer().telegram);

  readonly marketSource = computed(() => this.dashboard()?.sync?.market_source || 'CoinGecko');
  readonly bcpDate = computed(() => formatDayMonth(this.bcp()?.rate_date));

  /** Abre el panel tras el login: primera carga y actualización cada minuto. */
  start(session: Session): void {
    this.session.set(session);
    this.refresh();
    if (this.pollHandle === undefined) {
      this.pollHandle = window.setInterval(() => this.refresh(), 60_000);
    }
  }

  /** Cierra el panel (logout o sesión vencida) y limpia los datos de la cuenta. */
  stop(): void {
    this.request?.unsubscribe();
    if (this.pollHandle !== undefined) {
      window.clearInterval(this.pollHandle);
      this.pollHandle = undefined;
    }
    this.session.set(null);
    this.dashboard.set(null);
    this.favoriteIds.set(new Set());
    this.bcp.set(null);
    this.refreshing.set(false);
    this.error.set('');
    this.search.set('');
  }

  refresh(): void {
    if (this.refreshing() || !this.session()) {
      return;
    }
    this.refreshing.set(true);
    this.error.set('');
    this.tick.update((n) => n + 1);
    this.request = forkJoin({
      dashboard: this.market.dashboard(),
      favorites: this.market.favorites(),
      // El guaraní no frena al resto del panel si su endpoint falla.
      bcp: this.market.fx().pipe(catchError(() => of(null))),
    }).subscribe({
      next: ({ dashboard, favorites, bcp }) => {
        this.dashboard.set(dashboard);
        this.favoriteIds.set(new Set(favorites.items));
        if (bcp) {
          this.bcp.set(bcp);
        }
        this.refreshing.set(false);
      },
      error: (error: { status?: number }) => this.fail(error),
    });
  }

  /** Error de una carga: con 401 la sesión venció y se vuelve al login. */
  fail(error: { status?: number }, message = 'No se pudo actualizar el panel. Revisá el backend.'): void {
    this.refreshing.set(false);
    if (error.status === 401) {
      this.stop();
      return;
    }
    this.error.set(message);
  }

  isFavorite(id: string): boolean {
    return this.favoriteIds().has(id);
  }

  /** Marca o desmarca un favorito al instante y lo guarda; si falla, avisa y recarga. */
  toggleFavorite(id: string): boolean {
    const on = !this.isFavorite(id);
    const next = new Set(this.favoriteIds());
    if (on) {
      next.add(id);
    } else {
      next.delete(id);
    }
    this.favoriteIds.set(next);
    this.market.setFavorite(id, on).subscribe({
      error: (error: { status?: number }) => {
        this.fail(error, 'No se pudo guardar el favorito. Probá de nuevo.');
        this.refresh();
      },
    });
    return on;
  }

  /** Tasa oficial del BCP (guaraníes por unidad) de una moneda. */
  bcpRate(code: string): FXQuote | undefined {
    return this.bcp()?.items.find((item) => item.base === code);
  }
}
