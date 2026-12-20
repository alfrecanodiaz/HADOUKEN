import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { routes } from '../../app.routes';
import { MarketStore } from '../../market-store';
import { AlertList } from '../../models';
import { AlertsPage } from './alerts';

const list: AlertList = {
  items: [
    {
      id: 2, target_kind: 'currency', target: 'USD', source: 'sell', condition: 'below', value: 6900, base_value: 6950,
      channels: ['telegram'], active: false, armed: true, last_value: 6950, created_at: '2026-12-20T01:00:00Z',
      current: { value: 6950, name: 'Dólar en casas (mejor venta)', symbol: 'USD', source: 'DolarPy', where: 'Maxicambios' },
      available: true, path: '/#divisas',
    },
    {
      id: 1, target_kind: 'asset', target: 'bitcoin', source: '', condition: 'above', value: 100000, base_value: 95000,
      channels: ['push', 'telegram'], active: true, armed: false, last_value: 100500, created_at: '2026-12-19T01:00:00Z',
      last_triggered_at: '2026-12-20T00:30:00Z',
      current: { value: 100500, name: 'Bitcoin', symbol: 'BTC', image: '', source: 'CoinGecko' }, available: true, path: '/moneda/bitcoin',
    },
  ],
  channels: { push: { enabled: true, public_key: 'BEl6', subscriptions: 1 }, telegram: { enabled: true, linked: true, chat_name: '@ana' } },
  limits: { max_alerts: 50, min_gap_minutes: 30, rearm_margin: 0.005, max_per_hour: 20, min_change_pct: 0.1, max_change_pct: 100 },
};

describe('AlertsPage', () => {
  let http: HttpTestingController;
  let harness: RouterTestingHarness;

  beforeEach(async () => {
    TestBed.configureTestingModule({
      providers: [provideZonelessChangeDetection(), provideHttpClient(), provideHttpClientTesting(), provideRouter(routes)],
    });
    http = TestBed.inject(HttpTestingController);
    const store = TestBed.inject(MarketStore);
    store.session.set({ username: 'ana@example.com', is_admin: false });
    store.alertServer.set({ push: true, telegram: true });
    harness = await RouterTestingHarness.create();
  });

  it('lista las alertas con su estado, canales y el formulario', async () => {
    await harness.navigateByUrl('/alertas', AlertsPage);
    http.expectOne('/api/v1/alerts').flush(list);
    http.expectOne('/api/v1/alerts/events').flush({ items: [] });
    await harness.fixture.whenStable();
    const text = harness.routeNativeElement!.textContent ?? '';
    expect(text).toContain('Bitcoin sube de $100.000,00');
    expect(text).toContain('ya avisó');
    expect(text).toContain('Se vuelve a armar cuando baje de $99.500,00');
    expect(text).toContain('Dólar en casas (mejor venta) baja de ₲\u00a06.900');
    expect(text).toContain('Pausada');
    expect(text).toContain('Los avisos llegan al chat @ana');
    expect(text).toContain('0,5\u00a0% atrás');
    const switches = harness.routeNativeElement!.querySelectorAll('[role="switch"]');
    expect(switches.length).toBe(2);
    expect(switches[1].getAttribute('aria-checked')).toBe('true');
    expect(harness.routeNativeElement!.querySelector('app-alert-form button[type="submit"]')?.hasAttribute('disabled')).toBe(false);
  });

  it('crea una alerta de divisa con el dato del BCP', async () => {
    const store = TestBed.inject(MarketStore);
    store.bcp.set({ provider: 'BCP', source: 'BCP', rate_date: '2026-12-19', items: [{ provider: 'BCP', base: 'USD', currency: 'PYG', rate: 7000, rate_date: '2026-12-19', updated_at: '' }] } as never);
    await harness.navigateByUrl('/alertas', AlertsPage);
    http.expectOne('/api/v1/alerts').flush(list);
    http.expectOne('/api/v1/alerts/events').flush({ items: [] });
    await harness.fixture.whenStable();
    const root = harness.routeNativeElement!;
    const tab = Array.from(root.querySelectorAll<HTMLButtonElement>('app-alert-form .tab')).find((b) => b.textContent?.includes('Divisa'))!;
    tab.click();
    await harness.fixture.whenStable();
    const input = root.querySelector<HTMLInputElement>('app-alert-form input[name="value"]')!;
    input.value = '7.100';
    input.dispatchEvent(new Event('input'));
    await harness.fixture.whenStable();
    expect(root.textContent).toContain('Dólar oficial BCP superó ₲\u00a07.100');
    root.querySelector<HTMLFormElement>('app-alert-form form')!.dispatchEvent(new Event('submit'));
    const req = http.expectOne((r) => r.method === 'POST' && r.url === '/api/v1/alerts');
    expect(req.request.body).toEqual({ target_kind: 'currency', target: 'USD', source: 'BCP', condition: 'above', value: 7100, channels: ['push', 'telegram'] });
  });
});
