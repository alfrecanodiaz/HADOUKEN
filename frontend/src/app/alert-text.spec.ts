import { alertDetail, alertTitle, currencyTargetName, describeCondition, previewMessage } from './alert-text';
import { PriceAlert } from './models';

const base: PriceAlert = {
  id: 1, target_kind: 'asset', target: 'bitcoin', source: '', condition: 'above', value: 100000, base_value: 95000,
  channels: ['push'], active: true, armed: true, last_value: 95000, created_at: '2026-12-20T01:00:00Z',
  current: { value: 95000, name: 'Bitcoin', symbol: 'BTC', source: 'CoinGecko' }, available: true, path: '/moneda/bitcoin',
};

describe('alert-text', () => {
  it('describe la condición con formato es-PY', () => {
    expect(describeCondition('asset', 'above', 100000)).toBe('sube de $100.000,00');
    expect(describeCondition('currency', 'below', 6900)).toBe('baja de ₲\u00a06.900');
    expect(describeCondition('asset', 'change_pct', 5)).toBe('cambia 5\u00a0%');
    expect(describeCondition('asset', 'change_pct', 1.5)).toBe('cambia 1,5\u00a0%');
    expect(describeCondition('asset', 'change_pct', 2.25)).toBe('cambia 2,25\u00a0%');
  });

  it('arma título y detalle de una alerta', () => {
    expect(alertTitle(base)).toBe('Bitcoin sube de $100.000,00');
    expect(alertDetail(base)).toBe('Hoy $95.000,00 · faltan 5,3\u00a0%');
    expect(alertDetail({ ...base, armed: false, current: { ...base.current, value: 100500 } })).toBe('Hoy $100.500,00 · ya avisó');
    const change = { ...base, condition: 'change_pct' as const, value: 5, current: { ...base.current, value: 96900 } };
    expect(alertDetail(change)).toBe('Hoy $96.900,00 · +2,00\u00a0% desde $95.000,00');
    expect(alertDetail({ ...base, available: false })).toBe('Esperando el primer dato de la fuente');
  });

  it('nombra las divisas según la fuente', () => {
    expect(currencyTargetName('USD', 'BCP')).toBe('Dólar oficial BCP');
    expect(currencyTargetName('USD', 'sell')).toBe('Dólar en casas (mejor venta)');
    expect(currencyTargetName('USDT', 'buy')).toBe('USDT en casas (mejor compra)');
  });

  it('la vista previa usa el mismo texto que el backend', () => {
    const msg = previewMessage('asset', 'Bitcoin', 'above', 100000, 95000, 'CoinGecko');
    expect(msg.title).toBe('Bitcoin superó $100.000,00');
    expect(msg.body).toBe('Ahora $100.200,00 · CoinGecko. Datos informativos, no asesoramiento financiero.');
    expect(previewMessage('currency', 'Dólar oficial BCP', 'change_pct', 1, 7000, 'BCP vía Frankfurter').title).toBe(
      'Dólar oficial BCP subió 1,00\u00a0% desde ₲\u00a07.000',
    );
  });
});
