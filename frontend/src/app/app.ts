import {
  ChangeDetectorRef,
  Component,
  ElementRef,
  HostListener,
  inject,
  OnDestroy,
  OnInit,
  ViewChild,
  ViewEncapsulation,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { NavigationStart, Router, RouterLink, RouterOutlet } from '@angular/router';
import { Layout } from './layout';
import { MarketService } from './market.service';
import { MarketStore } from './market-store';
import { HOME_SECTIONS } from './pages/home/home';
import { formatCompact, formatCount, formatShare, formatTime } from './format';
import { Session } from './models';

/**
 * Cáscara de la app: login, cabecera fija (barra global + navegación), pie,
 * «Volver arriba» y navegación inferior. Cada página entra por el router:
 * `/` (inicio), `/moneda/:id` (ficha de cada moneda), `/cartera` y `/alertas`.
 *
 * `app.scss` va sin encapsular: tiene la cabecera y el inicio, y la comparten
 * las páginas (moneda, icono, tabla, gráfico). La ficha suma sus estilos propios.
 */
@Component({
  imports: [FormsModule, RouterLink, RouterOutlet],
  selector: 'app-root',
  styleUrl: './app.scss',
  templateUrl: './app.html',
  encapsulation: ViewEncapsulation.None,
})
export class App implements OnInit, OnDestroy {
  private readonly market = inject(MarketService);
  private readonly router = inject(Router);
  private readonly cdr = inject(ChangeDetectorRef);
  readonly store = inject(MarketStore);
  readonly layout = inject(Layout);

  loading = true;
  loginError = '';
  authMode: 'login' | 'signup' = 'login';
  signupEnabled = false;
  username = '';
  password = '';
  readonly navLinks = HOME_SECTIONS;
  /** La barra superior se esconde al bajar y reaparece al subir (como en los sitios de mercado). */
  headerHidden = false;
  showToTop = false;
  readonly formatCompact = formatCompact;
  readonly formatShare = formatShare;
  readonly formatCount = formatCount;
  readonly formatTime = formatTime;
  @ViewChild('searchInput') private searchInput?: ElementRef<HTMLInputElement>;
  @ViewChild('siteHeader') private set siteHeader(ref: ElementRef<HTMLElement> | undefined) {
    this.headerObserver?.disconnect();
    if (!ref || typeof ResizeObserver === 'undefined') {
      return;
    }
    this.headerObserver = new ResizeObserver(() => {
      const height = Math.round(ref.nativeElement.offsetHeight);
      if (height) {
        this.layout.headerHeight.set(height);
      }
    });
    this.headerObserver.observe(ref.nativeElement);
  }
  private headerObserver?: ResizeObserver;
  private lastScrollY = 0;
  private scrollFrame = 0;

  /** Sin zone.js: tras cambios en callbacks HTTP o de animación hay que avisarle a Angular. */
  private render(): void {
    this.cdr.markForCheck();
  }

  get authenticated(): boolean {
    return !!this.store.session();
  }

  get session(): Session | null {
    return this.store.session();
  }

  get dashboard() {
    return this.store.dashboard();
  }

  get refreshing(): boolean {
    return this.store.refreshing();
  }

  get marketSource(): string {
    return this.store.marketSource();
  }

  get btcShare(): number {
    return this.dashboard?.summary?.btc_dominance ?? 0;
  }

  get ethShare(): number {
    return this.dashboard?.summary?.eth_dominance ?? 0;
  }

  get fearGreed() {
    return this.dashboard?.sync?.fear_greed;
  }

  get accountLabel(): string {
    const name = this.session?.username ?? '';
    return name.includes('@') ? name.slice(0, 2).toUpperCase() : name.slice(0, 3).toUpperCase();
  }

  ngOnInit(): void {
    // El scroll al volver lo maneja la app (el inicio se rearma con datos asíncronos).
    history.scrollRestoration = 'manual';
    // Al salir del inicio se guarda dónde estaba, para volver al mismo lugar.
    this.router.events.subscribe((event) => {
      if (event instanceof NavigationStart && this.onHome) {
        this.layout.homeScrollY = window.scrollY;
      }
    });
    this.market.config().subscribe({
      next: (config) => {
        this.signupEnabled = config.signup_enabled;
        if (config.alerts) {
          this.store.alertServer.set(config.alerts);
        }
        this.render();
      },
      error: () => undefined,
    });
    this.market.session().subscribe({
      next: (session) => this.openDashboard(session),
      error: () => {
        this.loading = false;
        this.render();
      },
    });
  }

  ngOnDestroy(): void {
    this.headerObserver?.disconnect();
    cancelAnimationFrame(this.scrollFrame);
    this.store.stop();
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
      const headerHeight = this.layout.headerHeight();
      let hidden = this.headerHidden;
      if (y < headerHeight) {
        hidden = false;
      } else if (delta > 6) {
        hidden = true;
      } else if (delta < -6) {
        hidden = false;
      }
      if (Math.abs(delta) > 6 || y < headerHeight) {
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

  private get onHome(): boolean {
    return this.router.url.split(/[?#]/)[0] === '/';
  }

  /**
   * Enlaces de la cabecera y la navegación inferior. En el inicio bajan con scroll suave
   * a la sección; desde otra página vuelven al inicio y después bajan a la sección.
   */
  nav(id: string, event?: Event): void {
    event?.preventDefault();
    if (this.onHome) {
      this.layout.requestSection(id);
      return;
    }
    this.layout.homeScrollY = 0;
    void this.router.navigateByUrl('/').then(() => this.layout.requestSection(id));
  }

  /** El buscador filtra la tabla del inicio: desde otra página lleva a la tabla. */
  onSearch(value: string): void {
    this.store.search.set(value);
    if (!this.onHome && value.trim()) {
      this.nav('cripto');
    }
  }

  refresh(): void {
    this.store.refresh();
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
    this.loading = false;
    this.store.start(session ?? { username: this.username, is_admin: false });
    this.render();
  }

  closeDashboard(): void {
    this.loading = false;
    this.headerHidden = false;
    this.showToTop = false;
    this.store.stop();
    this.render();
  }
}
