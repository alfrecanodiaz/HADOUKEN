import { ChangeDetectorRef, Component, inject, input, OnDestroy, output } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { Subscription } from 'rxjs';
import { MarketService } from '../../market.service';
import { MarketStore } from '../../market-store';
import { Coin } from '../coin';
import { formatPrice, parseDecimal } from '../../format';
import {
  ALERT_CURRENCIES,
  currencyTargetName,
  formatAlertValue,
  previewMessage,
} from '../../alert-text';
import {
  AlertChannel,
  AlertChannels,
  AlertCondition,
  AlertSource,
  AlertTargetKind,
  Asset,
  ExchangeBoard,
  PriceAlert,
} from '../../models';

/**
 * Formulario «Nueva alerta» (tablero «Seguimiento» del canvas). En la página de alertas
 * elige cripto o divisa; en la ficha de una moneda llega con el activo fijo (`asset`).
 */
@Component({
  selector: 'app-alert-form',
  imports: [FormsModule, RouterLink, Coin],
  templateUrl: './alert-form.html',
  styleUrl: './alert-form.scss',
})
export class AlertForm implements OnDestroy {
  private readonly market = inject(MarketService);
  private readonly cdr = inject(ChangeDetectorRef);
  readonly store = inject(MarketStore);

  /** Activo fijo (ficha de la moneda); sin él, se elige cripto o divisa. */
  readonly asset = input<Asset | null>(null);
  /** Estado de los canales de la cuenta (navegador suscripto, Telegram vinculado). */
  readonly channels = input<AlertChannels | null>(null);
  /** Prefijo de los id del formulario, para que no choquen si hay dos en la página. */
  readonly idPrefix = input('al');
  readonly created = output<PriceAlert>();

  kind: AlertTargetKind = 'asset';
  condition: AlertCondition = 'above';
  value = '';
  currency = 'USD';
  source: AlertSource = 'BCP';
  board: ExchangeBoard | null = null;
  boardLoading = false;
  usePush = true;
  useTelegram = true;
  saving = false;
  error = '';
  notice = '';

  assetQuery = '';
  picked: Asset | null = null;
  suggestions: Asset[] = [];
  searching = false;

  readonly currencies = ALERT_CURRENCIES;
  readonly formatPrice = formatPrice;
  private searchSub?: Subscription;
  private boardSub?: Subscription;
  private saveSub?: Subscription;
  private searchHandle: number | undefined;

  private render(): void {
    this.cdr.markForCheck();
  }

  ngOnDestroy(): void {
    this.searchSub?.unsubscribe();
    this.boardSub?.unsubscribe();
    this.saveSub?.unsubscribe();
    window.clearTimeout(this.searchHandle);
  }

  /** Activo elegido: el fijo de la ficha o el que se buscó. */
  get selected(): Asset | null {
    return this.asset() ?? this.picked;
  }

  get targetKind(): AlertTargetKind {
    return this.asset() ? 'asset' : this.kind;
  }

  get pushReady(): boolean {
    const push = this.channels()?.push;
    return !!push?.enabled && (push.subscriptions ?? 0) > 0;
  }

  get telegramReady(): boolean {
    return !!this.channels()?.telegram.linked;
  }

  get pushOffered(): boolean {
    return !!this.channels()?.push.enabled;
  }

  get telegramOffered(): boolean {
    return !!this.channels()?.telegram.enabled;
  }

  get noChannel(): boolean {
    return !this.pushReady && !this.telegramReady;
  }

  get bcpAvailable(): boolean {
    return this.currencies.find((c) => c.code === this.currency)?.bcp ?? false;
  }

  /** Valor actual del objetivo elegido (0 si todavía no hay dato). */
  get current(): number {
    if (this.targetKind === 'asset') {
      return this.selected?.price ?? 0;
    }
    if (this.source === 'BCP') {
      return this.store.bcpRate(this.currency)?.rate ?? 0;
    }
    if (!this.board || this.board.stale) {
      return 0;
    }
    return (this.source === 'sell' ? this.board.best_sell?.sell : this.board.best_buy?.buy) ?? 0;
  }

  get currentWhere(): string {
    if (this.targetKind !== 'currency' || this.source === 'BCP' || !this.board) {
      return '';
    }
    return (this.source === 'sell' ? this.board.best_sell?.name : this.board.best_buy?.name) ?? '';
  }

  get targetName(): string {
    if (this.targetKind === 'asset') {
      return this.selected?.name ?? '';
    }
    return currencyTargetName(this.currency, this.source);
  }

  get sourceName(): string {
    if (this.targetKind === 'asset') {
      return this.store.marketSource();
    }
    if (this.source === 'BCP') {
      return 'BCP vía Frankfurter';
    }
    const row = this.source === 'sell' ? this.board?.best_sell : this.board?.best_buy;
    return row?.source_name ?? 'casas de cambio';
  }

  get unit(): string {
    if (this.condition === 'change_pct') {
      return '%';
    }
    return this.targetKind === 'currency' ? '₲' : '$';
  }

  get currentText(): string {
    return this.current ? formatAlertValue(this.targetKind, this.current) : '';
  }

  get preview(): { title: string; body: string } | null {
    const value = parseDecimal(this.value);
    if (!this.targetName || !Number.isFinite(value) || value <= 0 || !this.current) {
      return null;
    }
    const where = this.currentWhere ? ` en ${this.currentWhere}` : '';
    const message = previewMessage(this.targetKind, this.targetName, this.condition, value, this.current, this.sourceName);
    return { title: message.title, body: message.body.replace(' · ', `${where} · `) };
  }

  setKind(kind: AlertTargetKind): void {
    this.kind = kind;
    this.error = '';
    this.value = '';
    if (kind === 'currency') {
      this.loadBoard();
    }
  }

  setCondition(condition: AlertCondition): void {
    if (this.condition === condition) {
      return;
    }
    this.condition = condition;
    this.value = '';
    this.error = '';
  }

  setCurrency(code: string): void {
    this.currency = code;
    if (!this.bcpAvailable && this.source === 'BCP') {
      this.source = 'sell';
    }
    this.value = '';
    this.loadBoard();
  }

  setSource(source: AlertSource): void {
    this.source = source;
    this.value = '';
    this.loadBoard();
  }

  private loadBoard(): void {
    if (this.targetKind !== 'currency' || this.source === 'BCP') {
      return;
    }
    const currency = this.currency;
    this.boardLoading = true;
    this.boardSub?.unsubscribe();
    this.boardSub = this.market.exchanges(currency).subscribe({
      next: (board) => {
        if (currency === this.currency) {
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
  }

  onAssetInput(value: string): void {
    this.assetQuery = value;
    this.error = '';
    if (this.picked && value !== this.picked.name) {
      this.picked = null;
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

  pick(asset: Asset): void {
    this.picked = asset;
    this.assetQuery = asset.name;
    this.suggestions = [];
  }

  /** Sugerencia rápida: ±5 % del valor actual según la condición. */
  suggest(): void {
    if (!this.current) {
      return;
    }
    if (this.condition === 'change_pct') {
      this.value = '5';
      return;
    }
    const target = this.current * (this.condition === 'above' ? 1.05 : 0.95);
    const rounded = this.targetKind === 'currency' ? Math.round(target) : roundPrice(target);
    this.value = String(rounded).replace('.', ',');
  }

  save(): void {
    this.error = '';
    this.notice = '';
    const value = parseDecimal(this.value);
    const kind = this.targetKind;
    if (kind === 'asset' && !this.selected) {
      this.error = 'Elegí un activo de la lista.';
      return;
    }
    if (!Number.isFinite(value) || value <= 0) {
      this.error = this.condition === 'change_pct' ? 'Escribí el porcentaje, por ejemplo 5.' : 'Escribí el valor del aviso.';
      return;
    }
    const channels: AlertChannel[] = [];
    if (this.usePush && this.pushReady) channels.push('push');
    if (this.useTelegram && this.telegramReady) channels.push('telegram');
    if (!channels.length) {
      this.error = 'Elegí por dónde te avisamos. Primero activá un canal.';
      return;
    }
    this.saving = true;
    this.saveSub = this.market
      .createAlert({
        target_kind: kind,
        target: kind === 'asset' ? this.selected!.id : this.currency,
        source: kind === 'asset' ? '' : this.source,
        condition: this.condition,
        value,
        channels,
      })
      .subscribe({
        next: (alert) => {
          this.saving = false;
          this.value = '';
          this.notice = 'Listo, la alerta quedó activa.';
          this.created.emit(alert);
          this.render();
        },
        error: (error: { status?: number; error?: { error?: string } }) => {
          this.saving = false;
          if (error.status === 401) {
            this.store.fail(error);
          } else {
            this.error = error.error?.error ?? 'No se pudo crear la alerta. Probá de nuevo.';
          }
          this.render();
        },
      });
  }
}

/** Redondea un precio sugerido a 2–3 cifras significativas para que sea fácil de leer. */
function roundPrice(value: number): number {
  if (value >= 1000) return Math.round(value / 100) * 100;
  if (value >= 10) return Math.round(value);
  if (value >= 1) return Math.round(value * 100) / 100;
  const digits = Math.max(2, -Math.floor(Math.log10(value)) + 2);
  return Number(value.toFixed(digits));
}
