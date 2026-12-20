import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { routes } from '../../app.routes';
import { MarketStore } from '../../market-store';
import { Portfolio } from '../../models';
import { PortfolioPage } from './portfolio';

const portfolio: Portfolio = {
  holdings: [
    {
      asset_id: 'bitcoin', symbol: 'BTC', name: 'Bitcoin', image: '', price: 100000, change_24h: 2, has_price: true,
      quantity: 0.05, value_usd: 5000, value_pyg: 36_500_000, avg_cost_usd: 90000, cost_usd: 4500, cost_pyg: 31_500_000,
      pnl_usd: 500, pnl_pct: 11.111, pnl_pyg: 5_000_000, pnl_pyg_pct: 15.873, realized_usd: 0, day_change_usd: 98.04, share: 100,
    },
  ],
  totals: {
    value_usd: 5000, value_pyg: 36_500_000, cost_usd: 4500, cost_pyg: 31_500_000, pnl_usd: 500, pnl_pct: 11.111,
    pnl_pyg: 5_000_000, pnl_pyg_pct: 15.873, realized_usd: 0, realized_pyg: 0, day_change_usd: 98.04, day_change_pct: 2,
  },
  has_pyg: true,
  pyg_approx: false,
  usd_pyg: 7300,
  rate_date: '2026-12-18',
  transactions: [
    {
      id: 1, asset_id: 'bitcoin', side: 'buy', quantity: 0.05, price: 90000, currency: 'USD', executed_at: '2026-12-01T13:00:00Z',
      note: '', symbol: 'BTC', name: 'Bitcoin', image: '', total: 4500,
    },
  ],
  market_source: 'CoinGecko',
  fx_source: 'Banco Central del Paraguay vía Frankfurter',
};

describe('PortfolioPage', () => {
  let http: HttpTestingController;
  let harness: RouterTestingHarness;

  beforeEach(async () => {
    localStorage.clear();
    TestBed.configureTestingModule({
      providers: [provideZonelessChangeDetection(), provideHttpClient(), provideHttpClientTesting(), provideRouter(routes)],
    });
    http = TestBed.inject(HttpTestingController);
    TestBed.inject(MarketStore).session.set({ username: 'ana@example.com', is_admin: false });
    harness = await RouterTestingHarness.create();
  });

  it('muestra tenencias y resultado en dólares y en guaraníes', async () => {
    const page = await harness.navigateByUrl('/cartera', PortfolioPage);
    http.expectOne('/api/v1/portfolio').flush(portfolio);
    http.expectOne((req) => req.url === '/api/v1/portfolio/history' && req.params.get('days') === '30').flush({
      days: 30,
      source: 'Historial de Hadouken',
      items: [
        { at: '2026-12-01T13:00:00Z', value_usd: 4500, cost_usd: 4500, value_pyg: 31_500_000, cost_pyg: 31_500_000 },
        { at: '2026-12-19T13:00:00Z', value_usd: 5000, cost_usd: 4500, value_pyg: 36_500_000, cost_pyg: 31_500_000 },
      ],
    });
    await harness.fixture.whenStable();
    const el = harness.routeNativeElement as HTMLElement;
    let text = el.textContent!.replaceAll('\u00a0', ' ');
    expect(el.querySelector('h1')?.textContent).toContain('Mi cartera');
    expect(text).toContain('$5.000,00');
    expect(text).toContain('+$500,00');
    expect(text).toContain('+11,11 %');
    expect(text).toContain('$90.000,00');
    expect(text).toContain('Equivale a ₲ 36.500.000');
    expect(el.querySelectorAll('.pf-chart path')[1]?.getAttribute('d')).toMatch(/^M/);

    // En guaraníes, el resultado incluye la variación del dólar.
    page.setCurrency('PYG');
    await harness.fixture.whenStable();
    text = el.textContent!.replaceAll('\u00a0', ' ');
    expect(text).toContain('₲ 36.500.000');
    expect(text).toContain('+₲ 5.000.000');
    expect(text).toContain('+15,87 %');
    expect(localStorage.getItem('hadouken.cartera.moneda')).toBe('PYG');
  });

  it('valida y guarda una compra', async () => {
    const page = await harness.navigateByUrl('/cartera', PortfolioPage);
    http.expectOne('/api/v1/portfolio').flush({ ...portfolio, holdings: [], transactions: [] });
    http.expectOne((req) => req.url.endsWith('/portfolio/history')).flush({ days: 30, items: [] });
    await harness.fixture.whenStable();
    const el = harness.routeNativeElement as HTMLElement;
    expect(el.textContent).toContain('Todavía no cargaste operaciones');

    page.save();
    expect(page.formError).toBe('Elegí un activo de la lista.');

    page.onAssetInput('bit');
    await new Promise((resolve) => setTimeout(resolve, 300));
    http.expectOne((req) => req.url === '/api/v1/assets' && req.params.get('search') === 'bit').flush({
      items: [{ id: 'bitcoin', symbol: 'BTC', name: 'Bitcoin', image: '', price: 97000 }], total: 1, page: 1, page_size: 6,
    });
    page.pick(page.suggestions[0]);
    expect(page.price).toBe('97.000');
    page.quantity = '0,25';
    page.save();
    const req = http.expectOne((r) => r.method === 'POST' && r.url === '/api/v1/portfolio/transactions');
    expect(req.request.body.asset_id).toBe('bitcoin');
    expect(req.request.body.quantity).toBe(0.25);
    expect(req.request.body.price).toBe(97000);
    expect(req.request.body.side).toBe('buy');
    expect(req.request.body.currency).toBe('USD');
    req.flush({ id: 2 });
    http.expectOne('/api/v1/portfolio').flush(portfolio);
    http.expectOne((r) => r.url.endsWith('/portfolio/history')).flush({ days: 30, items: [] });
    expect(page.formNotice).toBe('Compra de 0,25 BTC guardada.');

    // Compra en guaraníes: el precio actual se propone en ₲ con el dólar del BCP.
    page.pick({ id: 'tether', symbol: 'USDT', name: 'Tether', image: '', price: 1 } as never);
    page.setPriceCurrency('PYG');
    expect(page.price).toBe('7.300');
    page.price = '7.250';
    page.quantity = '500';
    expect(page.formTotal.replaceAll('\u00a0', ' ')).toBe('₲ 3.625.000 ≈ $496,58');
    page.save();
    const pyg = http.expectOne((r) => r.method === 'POST' && r.url === '/api/v1/portfolio/transactions');
    expect(pyg.request.body.currency).toBe('PYG');
    expect(pyg.request.body.price).toBe(7250);
    // Volver a dólares convierte lo escrito.
    page.setPriceCurrency('USD');
    expect(page.price).toBe('0,993151');
  });
});
