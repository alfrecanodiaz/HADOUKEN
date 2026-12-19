import { provideHttpClient } from '@angular/common/http';
import {
  HttpTestingController,
  provideHttpClientTesting,
} from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { provideRouter, Router } from '@angular/router';
import { App } from './app';
import { routes } from './app.routes';
import { HomePage } from './pages/home/home';

describe('App', () => {
  let http: HttpTestingController;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [App],
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(),
        provideHttpClientTesting(),
        provideRouter(routes),
      ],
    }).compileComponents();
    http = TestBed.inject(HttpTestingController);
    await TestBed.inject(Router).navigateByUrl('/');
  });

  it('muestra el login habilitado cuando no hay sesión', async () => {
    const fixture = TestBed.createComponent(App);
    fixture.autoDetectChanges();
    await fixture.whenStable();

    http
      .expectOne('/api/v1/session')
      .flush({ error: 'No hay una sesión activa' }, { status: 401, statusText: 'Unauthorized' });
    await fixture.whenStable();

    const button = fixture.nativeElement.querySelector('.login-submit') as HTMLButtonElement;
    expect(button.disabled).toBe(false);
    expect(button.textContent).toContain('Ingresar al panel');
  });

  it('pasa al dashboard tras un login correcto sin interacción extra', async () => {
    const fixture = TestBed.createComponent(App);
    fixture.autoDetectChanges();
    await fixture.whenStable();
    http.expectOne('/api/v1/session').flush({}, { status: 401, statusText: 'Unauthorized' });
    await fixture.whenStable();

    const app = fixture.componentInstance;
    app.username = 'JOS';
    app.password = 'secret';
    app.login();
    http.expectOne('/api/v1/login').flush({ username: 'JOS' });
    await fixture.whenStable();

    expect(fixture.nativeElement.querySelector('.login-panel')).toBeNull();
    http.match(() => true);
  });

  it('ofrece crear cuenta cuando el backend habilita el registro', async () => {
    const fixture = TestBed.createComponent(App);
    fixture.autoDetectChanges();
    await fixture.whenStable();
    http.expectOne('/api/v1/config').flush({ signup_enabled: true });
    http.expectOne('/api/v1/session').flush({}, { status: 401, statusText: 'Unauthorized' });
    await fixture.whenStable();

    const tabs = fixture.nativeElement.querySelectorAll('.login-tabs .tab') as NodeListOf<HTMLButtonElement>;
    expect(tabs.length).toBe(2);
    tabs[1].click();
    await fixture.whenStable();
    const button = fixture.nativeElement.querySelector('.login-submit') as HTMLButtonElement;
    expect(button.textContent).toContain('Crear cuenta');
  });

  it('muestra el guaraní del BCP y la pizarra con la mejor venta marcada', async () => {
    const fixture = TestBed.createComponent(App);
    fixture.autoDetectChanges();
    await fixture.whenStable();
    http.expectOne('/api/v1/session').flush({ username: 'ana@example.com', is_admin: false });
    await fixture.whenStable();

    const row = (house: string, name: string, buy: number, sell: number, best: Partial<{ best_buy: boolean; best_sell: boolean }> = {}) => ({
      house, name, branches: 1, buy, sell, quoted_at: '2026-12-04T14:20:00Z', source: 'dolarpy',
      source_name: 'DolarPy', stale: false, best_buy: false, best_sell: false, ...best,
    });
    for (const request of http.match(() => true)) {
      const url = request.request.url;
      if (url === '/api/v1/dashboard') {
        request.flush({ summary: { assets: 0, market_cap: 0, volume_24h: 0, btc_dominance: 0, eth_dominance: 0, updated_at: '' }, fx: [], sync: { coingecko_configured: true, market_assets: 0, market_complete: false, refresh_seconds: 60 } });
      } else if (url === '/api/v1/assets') {
        request.flush({ items: [], total: 0, page: 1, page_size: 50 });
      } else if (url === '/api/v1/favorites') {
        request.flush({ items: [] });
      } else if (url === '/api/v1/fx') {
        request.flush({ provider: 'BCP', source: 'BCP', rate_date: '2026-12-04', items: [
          { provider: 'BCP', base: 'USD', currency: 'PYG', rate: 6312.61, rate_date: '2026-12-04', updated_at: '', prev_rate: 6300, prev_date: '2026-12-03' },
        ] });
      } else if (url === '/api/v1/exchanges') {
        const sell = row('bonanza', 'Bonanza Cambios', 6250, 6330, { best_sell: true });
        const buy = row('maxi', 'Maxicambios', 6280, 6345, { best_buy: true });
        request.flush({ currency: 'USD', houses: [sell, buy], references: [], best_buy: buy, best_sell: sell, sources: [], stale: false });
      } else if (!request.cancelled) {
        request.flush({});
      }
    }
    await fixture.whenStable();
    http.match((req) => req.url.includes('/history')).forEach((req) => req.flush({ provider: 'BCP', source: 'BCP', currency: 'USD', days: 90, items: [] }));
    await fixture.whenStable();

    const page = fixture.nativeElement as HTMLElement;
    const widget = page.querySelector('#guarani-hoy')!.textContent!.replaceAll('\u00a0', ' ');
    expect(widget).toContain('₲ 6.313');
    expect(widget).toContain('+0,20 %');
    const rows = page.querySelectorAll('#divisas .board-table tbody tr');
    expect(rows.length).toBe(2);
    expect(rows[0].textContent).toContain('Bonanza Cambios');
    expect(rows[0].querySelector('.is-best')?.textContent).toContain('Mejor');

    // El inicio entra por el router dentro de la cáscara.
    const home = fixture.debugElement.query(By.directive(HomePage)).componentInstance as HomePage;
    home.convAmount = '10';
    expect(home.converterResult).toBe('63.126');
    const link = page.querySelector('.market-table .name-btn');
    expect(link).toBeNull();
  });
});
