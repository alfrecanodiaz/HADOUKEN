import { formatGuarani, formatPercent, formatPrice } from './format';
import { AlertCondition, AlertSource, AlertTargetKind, PriceAlert } from './models';

/** Divisas con alerta; el BCP no publica USDT (solo casas, vía CriptoYa). */
export const ALERT_CURRENCIES: { code: string; name: string; bcp: boolean }[] = [
  { code: 'USD', name: 'Dólar', bcp: true },
  { code: 'BRL', name: 'Real', bcp: true },
  { code: 'ARS', name: 'Peso argentino', bcp: true },
  { code: 'EUR', name: 'Euro', bcp: true },
  { code: 'USDT', name: 'USDT', bcp: false },
];

/** Nombre del objetivo de una alerta de divisa según su fuente (igual que el backend). */
export function currencyTargetName(code: string, source: AlertSource): string {
  const name = ALERT_CURRENCIES.find((c) => c.code === code)?.name ?? code;
  if (source === 'BCP') return `${name} oficial BCP`;
  if (source === 'sell') return `${name} en casas (mejor venta)`;
  return `${name} en casas (mejor compra)`;
}

export function formatAlertValue(kind: AlertTargetKind, value: number): string {
  return kind === 'currency' ? formatGuarani(value) : formatPrice(value);
}

/** Porcentaje sin signo, con coma y espacio duro: `5 %`, `1,5 %`. */
export function formatPlainPercent(value: number): string {
  const abs = Math.abs(value);
  const digits = Number.isInteger(abs) ? 0 : Number.isInteger(Math.round(abs * 1e6) / 1e5) ? 1 : 2;
  return formatPercent(abs, digits).replace('+', '');
}

/** La condición en una frase corta: «sube de $100.000,00», «cambia 5 %». */
export function describeCondition(kind: AlertTargetKind, condition: AlertCondition, value: number): string {
  if (condition === 'above') return `sube de ${formatAlertValue(kind, value)}`;
  if (condition === 'below') return `baja de ${formatAlertValue(kind, value)}`;
  return `cambia ${formatPlainPercent(value)}`;
}

/** Título de una alerta en la lista: «Bitcoin sube de $100.000,00». */
export function alertTitle(alert: PriceAlert): string {
  const name = alert.current.name || alert.target;
  return `${name} ${describeCondition(alert.target_kind, alert.condition, alert.value)}`;
}

/** Detalle de una alerta: dónde está hoy y cuánto falta (o cuánto se movió). */
export function alertDetail(alert: PriceAlert): string {
  if (!alert.available || !alert.current.value) {
    return alert.current.stale ? 'Dato viejo de las casas: la alerta espera uno nuevo' : 'Esperando el primer dato de la fuente';
  }
  const now = formatAlertValue(alert.target_kind, alert.current.value);
  const where = alert.current.where ? ` en ${alert.current.where}` : '';
  if (alert.condition === 'change_pct') {
    if (!alert.base_value) {
      return `Hoy ${now}${where}`;
    }
    const moved = ((alert.current.value - alert.base_value) / alert.base_value) * 100;
    return `Hoy ${now}${where} · ${formatPercent(moved)} desde ${formatAlertValue(alert.target_kind, alert.base_value)}`;
  }
  if (!alert.armed) {
    return `Hoy ${now}${where} · ya avisó`;
  }
  const gap = Math.abs((alert.value - alert.current.value) / alert.current.value) * 100;
  return `Hoy ${now}${where} · faltan ${formatPercent(gap, 1).replace('+', '')}`;
}

/** Valor en el que una alerta que ya avisó se vuelve a armar (margen de 0,5 %). */
export function rearmValue(alert: PriceAlert, margin: number): number {
  return alert.condition === 'above' ? alert.value * (1 - margin) : alert.value * (1 + margin);
}

/** Vista previa del aviso que va a llegar (mismo texto que arma el backend). */
export function previewMessage(
  kind: AlertTargetKind,
  name: string,
  condition: AlertCondition,
  value: number,
  current: number,
  source: string,
): { title: string; body: string } {
  const format = (n: number) => formatAlertValue(kind, n);
  let title: string;
  let now = current;
  if (condition === 'above') {
    title = `${name} superó ${format(value)}`;
    now = current > value ? current : value * 1.002;
  } else if (condition === 'below') {
    title = `${name} bajó de ${format(value)}`;
    now = current && current < value ? current : value * 0.998;
  } else {
    now = current * (1 + value / 100);
    title = `${name} subió ${formatPercent(value, 2).replace('+', '')} desde ${format(current)}`;
  }
  return { title, body: `Ahora ${format(now)} · ${source}. Datos informativos, no asesoramiento financiero.` };
}

export const CHANNEL_LABELS: Record<string, string> = {
  push: 'Navegador',
  telegram: 'Telegram',
};
