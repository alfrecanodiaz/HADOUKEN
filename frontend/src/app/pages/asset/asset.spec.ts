import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { routes } from '../../app.routes';
import { MarketStore } from '../../market-store';
import { Asset } from '../../models';
import { AssetPage } from './asset';

const bitcoin: Asset = {
  id: 'bitcoin', symbol: 'BTC', name: 'Bitcoin', image: '', rank: 1, price: 97000, market_cap: 1.9e12,
  volume_24h: 5.7e10, high_24h: 99000, low_24h: 95000, change_1h: 0.3, change_24h: 2.18, change_7d: -4,
  last_updated: '2026-12-19T22:24:00Z', recorded_at: '2026-12-19T22:24:00Z', sparkline_7d: [90000, 95000, 97000],
};

describe('AssetPage', () => {
  let http: HttpTestingController;
  let harness: RouterTestingHarness;

  beforeEach(async () => {
    TestBed.configureTestingModule({
      providers: [provideZonelessChangeDetection(), provideHttpClient(), provideHttpClientTesting(), provideRouter(routes)],
    });
    http = TestBed.inject(HttpTestingController);
    // Sesión abierta y tasa del BCP, como las deja la cáscara tras el login.
    const store = TestBed.inject(MarketStore);
    store.session.set({ username: 'ana@example.com', is_admin: false });
    store.bcp.set({
      provider: 'BCP', source: 'BCP', rate_date: '2026-12-18', last_success: '', error: '',
      items: [{ provider: 'BCP', base: 'USD', currency: 'PYG', rate: 6241, rate_date: '2026-12-18', updated_at: '' }],
    } as never);
    harness = await RouterTestingHarness.create();
  });

  it('muestra precio, guaraníes, gráfico y conversor de la moneda', async () => {
    const page = await harness.navigateByUrl('/moneda/bitcoin', AssetPage);
    http.expectOne('/api/v1/assets/bitcoin').flush(bitcoin);
    http.expectOne((req) => req.url === '/api/v1/assets/bitcoin/history' && req.params.get('hours') === '24').flush({
      hours: 24,
      items: [{ at: '2026-12-18T22:30:00Z', price: 95000 }, { at: '2026-12-19T22:24:00Z', price: 97000 }],
    });
    await harness.fixture.whenStable();

    const el = harness.routeNativeElement as HTMLElement;
    const text = el.textContent!.replaceAll('\u00a0', ' ');
    expect(el.querySelector('h1')?.textContent).toContain('Bitcoin');
    expect(text).toContain('$97.000,00');
    expect(text).toContain('≈ ₲ 605.377.000');
    expect(el.querySelector('.asset-chart path')?.getAttribute('d')).toMatch(/^M/);
    expect(text).toContain('+2,11 %');
    page.amount = '0,5';
    await harness.fixture.whenStable();
    expect(page.amountUsd).toBe('48.500');
    expect(page.amountPyg).toBe('302.688.500');

    // Cambiar de período pide el historial de 7 días.
    (Array.from(el.querySelectorAll('.chart-head .tab')) as HTMLButtonElement[]).find((tab) => tab.textContent?.includes('7 d'))!.click();
    http.expectOne((req) => req.params.get('hours') === '168').flush({ hours: 168, items: [] });
    await harness.fixture.whenStable();
    // Sin historial propio usa la tendencia de 7 días del proveedor y lo dice.
    expect(el.textContent).toContain('Tendencia de 7 días del proveedor');
  });

  it('muestra 30 d, 90 d y 1 año con la fuente del historial largo', async () => {
    await harness.navigateByUrl('/moneda/bitcoin', AssetPage);
    http.expectOne('/api/v1/assets/bitcoin').flush(bitcoin);
    http.expectOne((req) => req.url.endsWith('/history')).flush({ hours: 24, items: [], backfill: 'requested', source: 'Hadouken' });
    await harness.fixture.whenStable();
    const el = harness.routeNativeElement as HTMLElement;
    const tabs = Array.from(el.querySelectorAll('.chart-head .tab')) as HTMLButtonElement[];
    expect(tabs.map((tab) => tab.textContent?.trim())).toEqual(['24 h', '7 d', '30 d', '90 d', '1 año']);

    // Mientras se carga el año, la serie corta muestra el aviso.
    tabs.find((tab) => tab.textContent?.includes('1 año'))!.click();
    const recent = new Date(Date.now() - 3 * 86400_000).toISOString();
    const now = new Date().toISOString();
    http.expectOne((req) => req.params.get('hours') === '8760').flush({
      hours: 8760, backfill: 'requested', source: 'Hadouken',
      items: [{ at: recent, price: 95000 }, { at: now, price: 97000 }],
    });
    await harness.fixture.whenStable();
    expect(el.textContent).toContain('Estamos cargando el historial del último año');

    // Con el año cargado, nombra la fuente y la resolución, y fechas sin hora.
    tabs.find((tab) => tab.textContent?.includes('90 d'))!.click();
    const old = new Date(Date.now() - 89 * 86400_000);
    http.expectOne((req) => req.params.get('hours') === '2160').flush({
      hours: 2160, backfill: 'done', source: 'Hadouken y CoinGecko',
      items: [{ at: old.toISOString(), price: 60000 }, { at: now, price: 97000 }],
    });
    await harness.fixture.whenStable();
    const text = el.textContent!.replaceAll('\u00a0', ' ');
    expect(text).not.toContain('Estamos cargando');
    expect(text).toContain('Historial de Hadouken y CoinGecko, una cotización por hora');
    expect(text).toContain(`${old.getFullYear()} –`);
    expect(text).toContain('+61,67 %');
  });

  it('explica cuando la moneda no existe', async () => {
    await harness.navigateByUrl('/moneda/no-existe', AssetPage);
    http.expectOne('/api/v1/assets/no-existe').flush({ error: 'No existe ese activo' }, { status: 404, statusText: 'Not Found' });
    http.expectOne((req) => req.url.endsWith('/history')).flush({ hours: 24, items: [] });
    await harness.fixture.whenStable();
    expect((harness.routeNativeElement as HTMLElement).querySelector('h1')?.textContent).toContain('No encontramos esa moneda');
  });

  it('marca y desmarca favoritos desde la ficha', async () => {
    await harness.navigateByUrl('/moneda/bitcoin', AssetPage);
    http.expectOne('/api/v1/assets/bitcoin').flush(bitcoin);
    http.expectOne((req) => req.url.endsWith('/history')).flush({ hours: 24, items: [] });
    await harness.fixture.whenStable();
    const button = (harness.routeNativeElement as HTMLElement).querySelector('.fav-btn') as HTMLButtonElement;
    button.click();
    const put = http.expectOne('/api/v1/favorites/bitcoin');
    expect(put.request.method).toBe('PUT');
    put.flush(null);
    await harness.fixture.whenStable();
    expect(button.getAttribute('aria-pressed')).toBe('true');
    expect(button.textContent).toContain('En favoritos');
  });
});
