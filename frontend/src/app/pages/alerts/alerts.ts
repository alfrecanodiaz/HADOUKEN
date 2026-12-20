import { ChangeDetectorRef, Component, inject, OnDestroy, OnInit } from '@angular/core';
import { Title } from '@angular/platform-browser';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { Subscription } from 'rxjs';
import { Layout } from '../../layout';
import { MarketStore } from '../../market-store';
import { MarketService } from '../../market.service';
import { Coin } from '../../ui/coin';
import { AlertForm } from '../../ui/alert-form/alert-form';
import { formatDateTime, formatPercent, formatTime } from '../../format';
import { alertDetail, alertTitle, CHANNEL_LABELS, formatAlertValue, rearmValue } from '../../alert-text';
import { disablePush, enablePush, pushState, PushState } from '../../push';
import { AlertEvent, AlertList, PriceAlert } from '../../models';

/**
 * Alertas (ruta `/alertas`), según el tablero «Seguimiento» del canvas: lista de alertas
 * con su estado, historial de avisos, formulario «Nueva alerta» y los canales (Web Push
 * en este navegador y Telegram). La ruta existe solo si el servidor tiene algún canal.
 */
@Component({
  imports: [RouterLink, Coin, AlertForm],
  selector: 'app-alerts',
  templateUrl: './alerts.html',
  styleUrl: './alerts.scss',
})
export class AlertsPage implements OnInit, OnDestroy {
  private readonly market = inject(MarketService);
  private readonly title = inject(Title);
  private readonly cdr = inject(ChangeDetectorRef);
  private readonly layout = inject(Layout);
  private readonly route = inject(ActivatedRoute);
  readonly store = inject(MarketStore);

  data: AlertList | null = null;
  events: AlertEvent[] = [];
  loading = true;
  loadError = '';
  tab: 'active' | 'history' = 'active';
  confirmDelete: number | null = null;
  busy: number | null = null;
  listError = '';

  push: PushState = 'off';
  pushBusy = false;
  pushError = '';
  telegramUrl = '';
  telegramExpires = '';
  telegramBusy = false;
  telegramError = '';
  testBusy = false;
  testResult = '';

  readonly alertTitle = alertTitle;
  readonly alertDetail = alertDetail;
  readonly channelLabels = CHANNEL_LABELS;
  readonly formatDateTime = formatDateTime;
  private loadSub?: Subscription;
  private eventsSub?: Subscription;
  private pollHandle: number | undefined;

  private render(): void {
    this.cdr.markForCheck();
  }

  ngOnInit(): void {
    this.layout.currentSection.set('alertas');
    this.title.setTitle('Alertas · Hadouken');
    window.scrollTo({ top: 0, behavior: 'auto' });
    void pushState().then((state) => {
      this.push = state;
      this.render();
    });
    this.load();
    this.loadEvents();
  }

  ngOnDestroy(): void {
    this.loadSub?.unsubscribe();
    this.eventsSub?.unsubscribe();
    window.clearInterval(this.pollHandle);
  }

  get alerts(): PriceAlert[] {
    return this.data?.items ?? [];
  }

  get activeCount(): number {
    return this.alerts.filter((a) => a.active).length;
  }

  /** Margen de rearme como texto: `0,5 %`. */
  get marginText(): string {
    return formatPercent((this.data?.limits.rearm_margin ?? 0) * 100, 1).replace('+', '');
  }

  get anyChannelReady(): boolean {
    const channels = this.data?.channels;
    return !!channels && ((channels.push.subscriptions ?? 0) > 0 || channels.telegram.linked);
  }

  load(): void {
    this.loadSub?.unsubscribe();
    this.loadSub = this.market.alerts().subscribe({
      next: (data) => {
        const wasLinked = this.data?.channels.telegram.linked;
        this.data = data;
        this.loading = false;
        this.loadError = '';
        if (data.channels.telegram.linked && !wasLinked) {
          this.telegramUrl = '';
          window.clearInterval(this.pollHandle);
        }
        this.render();
        if (this.route.snapshot.fragment === 'canales') {
          requestAnimationFrame(() => document.getElementById('canales')?.scrollIntoView({ block: 'start' }));
        }
      },
      error: (error: { status?: number }) => {
        this.loading = false;
        if (error.status === 401) {
          this.store.fail(error);
        } else if (error.status === 404) {
          this.loadError = 'Las alertas no están habilitadas en este servidor: faltan las claves de Web Push o el bot de Telegram.';
        } else {
          this.loadError = 'No se pudieron cargar tus alertas. Revisá el backend y probá de nuevo.';
        }
        this.render();
      },
    });
  }

  private loadEvents(): void {
    this.eventsSub?.unsubscribe();
    this.eventsSub = this.market.alertEvents().subscribe({
      next: (result) => {
        this.events = result.items;
        this.render();
      },
      error: () => undefined,
    });
  }

  setTab(tab: 'active' | 'history'): void {
    this.tab = tab;
    if (tab === 'history') {
      this.loadEvents();
    }
  }

  onCreated(): void {
    this.tab = 'active';
    this.load();
  }

  rearmText(alert: PriceAlert): string {
    const limits = this.data?.limits;
    if (!limits || alert.condition === 'change_pct') {
      return '';
    }
    const verb = alert.condition === 'above' ? 'baje de' : 'suba de';
    return `Se vuelve a armar cuando ${verb} ${formatAlertValue(alert.target_kind, rearmValue(alert, limits.rearm_margin))}`;
  }

  firedText(alert: PriceAlert): string {
    return alert.last_triggered_at ? `Último aviso: ${formatDateTime(alert.last_triggered_at)}` : '';
  }

  coinSymbol(alert: PriceAlert): string {
    return alert.target_kind === 'currency' ? '₲' : (alert.current.symbol ?? alert.target);
  }

  toggle(alert: PriceAlert): void {
    this.busy = alert.id;
    this.listError = '';
    this.market.setAlertActive(alert.id, !alert.active).subscribe({
      next: () => {
        this.busy = null;
        this.load();
      },
      error: () => {
        this.busy = null;
        this.listError = 'No se pudo cambiar la alerta. Probá de nuevo.';
        this.render();
      },
    });
  }

  askDelete(id: number | null): void {
    this.confirmDelete = id;
  }

  remove(alert: PriceAlert): void {
    this.busy = alert.id;
    this.market.deleteAlert(alert.id).subscribe({
      next: () => {
        this.busy = null;
        this.confirmDelete = null;
        this.load();
      },
      error: () => {
        this.busy = null;
        this.listError = 'No se pudo borrar la alerta. Probá de nuevo.';
        this.render();
      },
    });
  }

  async togglePush(): Promise<void> {
    const key = this.data?.channels.push.public_key;
    if (!key || this.pushBusy) {
      return;
    }
    this.pushBusy = true;
    this.pushError = '';
    this.render();
    try {
      if (this.push === 'on') {
        const endpoint = await disablePush();
        if (endpoint) {
          await new Promise<void>((resolve) => this.market.unsubscribePush(endpoint).subscribe({ complete: resolve, error: () => resolve() }));
        }
        this.push = 'off';
      } else {
        const subscription = await enablePush(key);
        await new Promise<void>((resolve, reject) =>
          this.market.subscribePush(subscription).subscribe({
            complete: resolve,
            error: (e: { error?: { error?: string } }) => reject(new ServerError(e.error?.error ?? '')),
          }),
        );
        this.push = 'on';
      }
    } catch (error) {
      const message = (error as Error).message;
      if (message === 'denied') {
        this.push = 'denied';
      } else if (message === 'dismissed') {
        this.pushError = 'No diste permiso. Tocá de nuevo y elegí «Permitir».';
      } else if (error instanceof ServerError && message) {
        this.pushError = message;
      } else {
        this.pushError = 'No se pudieron activar las notificaciones en este navegador.';
      }
    }
    this.pushBusy = false;
    this.load();
  }

  linkTelegram(): void {
    this.telegramBusy = true;
    this.telegramError = '';
    this.market.linkTelegram().subscribe({
      next: (result) => {
        this.telegramBusy = false;
        this.telegramUrl = result.url;
        this.telegramExpires = formatTime(result.expires_at);
        // Mientras el enlace está vigente se mira cada 4 s si ya se vinculó.
        window.clearInterval(this.pollHandle);
        const until = Date.parse(result.expires_at);
        this.pollHandle = window.setInterval(() => {
          if (Date.now() > until) {
            window.clearInterval(this.pollHandle);
            this.telegramUrl = '';
            this.render();
            return;
          }
          this.load();
        }, 4000);
        this.render();
      },
      error: (error: { error?: { error?: string } }) => {
        this.telegramBusy = false;
        this.telegramError = error.error?.error ?? 'No se pudo crear el enlace. Probá de nuevo.';
        this.render();
      },
    });
  }

  unlinkTelegram(): void {
    this.telegramBusy = true;
    this.market.unlinkTelegram().subscribe({
      next: () => {
        this.telegramBusy = false;
        this.load();
      },
      error: () => {
        this.telegramBusy = false;
        this.telegramError = 'No se pudo desvincular. Probá de nuevo.';
        this.render();
      },
    });
  }

  sendTest(): void {
    this.testBusy = true;
    this.testResult = '';
    this.market.testAlert().subscribe({
      next: ({ results }) => {
        this.testBusy = false;
        const failed = Object.entries(results).filter(([, error]) => error);
        this.testResult = failed.length
          ? `No llegó por ${failed.map(([channel]) => CHANNEL_LABELS[channel]).join(' ni ')}: ${failed[0][1]}.`
          : `Listo: mandamos un aviso de prueba por ${Object.keys(results).map((c) => CHANNEL_LABELS[c]).join(' y ')}.`;
        this.loadEvents();
        this.render();
      },
      error: (error: { error?: { error?: string } }) => {
        this.testBusy = false;
        this.testResult = error.error?.error ?? 'No se pudo mandar el aviso de prueba.';
        this.render();
      },
    });
  }
}

/** Error con el mensaje del backend, para mostrarlo tal cual. */
class ServerError extends Error {}
