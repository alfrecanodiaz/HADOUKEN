/**
 * Formatos de números, fechas y textos · DESIGN.md § 5 «Contenido y formato».
 * Toda la UI formatea con estas funciones: no usar Intl ni toFixed sueltos en plantillas.
 */

const LOCALE = 'es-PY';
const MINUS = '−';
/** Espacio duro: el número y su unidad nunca se separan en dos líneas. */
export const NBSP = '\u00a0';

function decimal(value: number, min: number, max: number): string {
  return new Intl.NumberFormat(LOCALE, {
    minimumFractionDigits: min,
    maximumFractionDigits: max,
  }).format(Math.abs(value));
}

/** Precio en USD: `$46.980,00`; más decimales para activos de menos de un dólar. */
export function formatPrice(value: number): string {
  if (!Number.isFinite(value)) {
    return '—';
  }
  const abs = Math.abs(value);
  const digits = abs >= 1 ? [2, 2] : abs >= 0.01 ? [4, 4] : [2, 8];
  return `${value < 0 ? MINUS : ''}$${decimal(value, digits[0], digits[1])}`;
}

/** Monto grande abreviado: `M` millones, `mil M` miles de millones, `billones` 10¹². Nunca `B`. */
export function formatCompact(value: number, currency = '$'): string {
  if (!Number.isFinite(value) || value === 0) {
    return `${currency}0`;
  }
  const abs = Math.abs(value);
  const sign = value < 0 ? MINUS : '';
  if (abs >= 1e12) return `${sign}${currency}${decimal(value / 1e12, 0, 2)}${NBSP}billones`;
  if (abs >= 1e9) return `${sign}${currency}${decimal(value / 1e9, 0, 1)}${NBSP}mil${NBSP}M`;
  if (abs >= 1e6) return `${sign}${currency}${decimal(value / 1e6, 0, 1)}${NBSP}M`;
  return `${sign}${currency}${decimal(value, 0, 0)}`;
}

/** Variación porcentual con signo y espacio antes de `%`: `+7,87 %`, `−22,61 %`. */
export function formatPercent(value: number, digits = 2): string {
  if (!Number.isFinite(value)) {
    return '—';
  }
  const rounded = Number(value.toFixed(digits));
  const sign = rounded > 0 ? '+' : rounded < 0 ? MINUS : '';
  return `${sign}${decimal(rounded, digits, digits)}${NBSP}%`;
}

/** Número genérico con formato local (tipos de cambio, montos convertidos). */
export function formatNumber(value: number, maxDigits = 4): string {
  if (!Number.isFinite(value)) {
    return '—';
  }
  const abs = Math.abs(value);
  const min = abs >= 1000 ? 0 : 2;
  const max = abs >= 1000 ? 2 : abs >= 1 ? maxDigits : 8;
  return `${value < 0 ? MINUS : ''}${decimal(value, min, Math.max(min, max))}`;
}

/** Cantidades enteras (activos, páginas): `1.334`, sin decimales. */
export function formatCount(value: number): string {
  return Number.isFinite(value) ? new Intl.NumberFormat(LOCALE, { maximumFractionDigits: 0 }).format(value) : '—';
}

/** Clase de chip según el signo de la variación. */
export function trendClass(value: number): 'chip-up' | 'chip-down' | 'chip-flat' {
  const rounded = Number(value.toFixed(2));
  return rounded > 0 ? 'chip-up' : rounded < 0 ? 'chip-down' : 'chip-flat';
}

/** Hora de 24 h: `23:23`. */
export function formatTime(value?: string | Date): string {
  if (!value) {
    return '';
  }
  return new Intl.DateTimeFormat(LOCALE, { hour: '2-digit', minute: '2-digit', hour12: false }).format(
    new Date(value),
  );
}

/** Fecha editorial: `Domingo 6 de diciembre`. */
export function formatLongDate(value: Date = new Date()): string {
  const text = new Intl.DateTimeFormat(LOCALE, { weekday: 'long', day: 'numeric', month: 'long' }).format(
    value,
  );
  const clean = text.replace(',', '');
  return clean.charAt(0).toUpperCase() + clean.slice(1);
}

const CURRENCY_NAMES: Record<string, string> = {
  USD: 'Dólar estadounidense',
  EUR: 'Euro',
  GBP: 'Libra esterlina',
  JPY: 'Yen japonés',
  CHF: 'Franco suizo',
  CAD: 'Dólar canadiense',
  AUD: 'Dólar australiano',
  BRL: 'Real brasileño',
  ARS: 'Peso argentino',
  PYG: 'Guaraní',
  UYU: 'Peso uruguayo',
  CLP: 'Peso chileno',
  BOB: 'Boliviano',
  MXN: 'Peso mexicano',
  CNY: 'Yuan chino',
  USDT: 'Tether (dólar cripto)',
};

export function currencyName(code: string): string {
  return CURRENCY_NAMES[code] ?? code;
}

export interface Headline {
  name: string;
  verb: string;
  day: string;
  rest: string;
}

/**
 * Titular editorial construido con datos reales (DESIGN.md § 1.2):
 * «Bitcoin sube 7,87 % hoy, pero sigue 22,6 % abajo en la semana.»
 */
export function buildHeadline(name: string, change24h: number, change7d: number): Headline {
  const dayUp = change24h >= 0;
  const day = formatPercent(Math.abs(change24h)).replace('+', '');
  const week = formatPercent(Math.abs(change7d), 1).replace('+', '');
  const verb = Math.abs(change24h) < 0.005 ? 'se mantiene' : dayUp ? 'sube' : 'baja';
  let rest: string;
  if (Math.abs(change7d) < 0.05) {
    rest = ' hoy y queda estable en la semana.';
  } else if (change7d >= 0) {
    rest = dayUp ? ` hoy y suma ${week} en la semana.` : ` hoy, pero sigue ${week} arriba en la semana.`;
  } else {
    rest = dayUp ? ` hoy, pero sigue ${week} abajo en la semana.` : ` hoy y acumula ${week} de baja en la semana.`;
  }
  return { name, verb, day: verb === 'se mantiene' ? '' : day, rest };
}

/** Trazo SVG de una serie escalada a un ancho y alto dados (sparklines y gráfico). */
export function linePath(values: number[], width: number, height: number, padding = 2): string {
  const finite = values.filter((value) => Number.isFinite(value));
  if (finite.length < 2) {
    return '';
  }
  const min = Math.min(...finite);
  const max = Math.max(...finite);
  const range = max - min || Math.abs(max) * 1e-6 || 1;
  const usable = height - padding * 2;
  return finite
    .map((value, index) => {
      const x = (index / (finite.length - 1)) * width;
      const y = padding + usable - ((value - min) / range) * usable;
      return `${index === 0 ? 'M' : 'L'}${x.toFixed(1)} ${y.toFixed(1)}`;
    })
    .join(' ');
}

export type TrendDirection = 'up' | 'down' | 'flat';

/** Dirección de una variación redondeada a 2 decimales (para el triángulo ▲ ▼). */
export function trendDirection(value: number): TrendDirection {
  const rounded = Number((Number.isFinite(value) ? value : 0).toFixed(2));
  return rounded > 0 ? 'up' : rounded < 0 ? 'down' : 'flat';
}

/** Variación sin signo, para usar junto al triángulo: `2,18 %`. */
export function formatAbsPercent(value: number, digits = 2): string {
  if (!Number.isFinite(value)) {
    return '—';
  }
  return `${decimal(Number(Math.abs(value).toFixed(digits)), digits, digits)}${NBSP}%`;
}

/** Porcentaje de participación sin signo y con un decimal: `52,8 %`. */
export function formatShare(value: number): string {
  return Number.isFinite(value) ? `${decimal(value, 1, 1)}${NBSP}%` : '—';
}

/**
 * Punto sobre un semicírculo de radio `r` centrado en (cx, cy) para un valor de 0 a 100
 * (0 = izquierda, 100 = derecha). Lo usa el medidor de miedo y codicia.
 */
export function gaugePoint(value: number, cx = 60, cy = 62, r = 50): { x: number; y: number } {
  const clamped = Math.min(100, Math.max(0, Number.isFinite(value) ? value : 50));
  const angle = Math.PI * (1 - clamped / 100);
  return { x: Number((cx + r * Math.cos(angle)).toFixed(1)), y: Number((cy - r * Math.sin(angle)).toFixed(1)) };
}

/**
 * Guaraníes: `₲ 6.312`, sin decimales (DESIGN.md § 5). Solo las tasas por unidad
 * menores a ₲ 100 (peso argentino, yen) llevan dos decimales para no perder el dato: `₲ 5,23`.
 */
export function formatGuarani(value: number): string {
  if (!Number.isFinite(value)) {
    return '—';
  }
  const abs = Math.abs(value);
  const digits = abs > 0 && abs < 100 ? 2 : 0;
  return `${value < 0 ? MINUS : ''}₲${NBSP}${decimal(Math.round(value * 100) / 100, digits, digits)}`;
}

/** Fecha corta de un día publicado (`2026-12-04`): `4 de diciembre`. Sin corrimiento de zona. */
export function formatDayMonth(isoDate?: string): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(isoDate ?? '');
  if (!match) {
    return '';
  }
  const date = new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]));
  return new Intl.DateTimeFormat(LOCALE, { day: 'numeric', month: 'long' }).format(date);
}

/** Variación porcentual entre dos valores; 0 si falta el anterior. */
export function changePercent(current: number, previous?: number): number {
  return previous && previous > 0 && Number.isFinite(current) ? ((current - previous) / previous) * 100 : 0;
}

const SHORT_MONTHS = ['ene', 'feb', 'mar', 'abr', 'may', 'jun', 'jul', 'ago', 'sept', 'oct', 'nov', 'dic'];

/** Momento de una cotización para rangos de gráficos: `hoy 22:24` o `12 dic 22:24`. */
export function formatMoment(value?: string | Date, now: Date = new Date()): string {
  if (!value) {
    return '';
  }
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return '';
  }
  const sameDay =
    date.getFullYear() === now.getFullYear() && date.getMonth() === now.getMonth() && date.getDate() === now.getDate();
  const day = sameDay ? 'hoy' : `${date.getDate()}${NBSP}${SHORT_MONTHS[date.getMonth()]}`;
  return `${day} ${formatTime(date)}`;
}

/** Día de un punto en rangos largos del gráfico: `12 dic 2025`, sin hora. */
export function formatChartDay(value?: string | Date): string {
  if (!value) {
    return '';
  }
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return '';
  }
  return `${date.getDate()}${NBSP}${SHORT_MONTHS[date.getMonth()]}${NBSP}${date.getFullYear()}`;
}

/**
 * Lee un número escrito por la persona: acepta formato es-PY (`1.445,17`, `0,5`) y
 * también el punto como decimal (`0.5`). Un punto seguido de grupos de tres cifras
 * sin coma (`1.500`, `12.000.000`) se toma como separador de miles. NaN si no es un número.
 */
export function parseDecimal(text: string): number {
  const clean = (text ?? '').trim().replace(/\s|\u00a0/g, '').replace(/^\$|^₲/, '');
  if (!clean) {
    return NaN;
  }
  let normalized: string;
  if (clean.includes(',')) {
    normalized = clean.replace(/\./g, '').replace(',', '.');
  } else if (/^[1-9]\d{0,2}(\.\d{3})+$/.test(clean)) {
    normalized = clean.replace(/\./g, '');
  } else {
    normalized = clean;
  }
  if (!/^\d*\.?\d+$|^\d+\.$/.test(normalized)) {
    return NaN;
  }
  return Number(normalized);
}

/** Cantidad de un activo, sin ceros de relleno y hasta 8 decimales: `0,05`, `1.200`. */
export function formatQuantity(value: number): string {
  if (!Number.isFinite(value)) {
    return '—';
  }
  return `${value < 0 ? MINUS : ''}${decimal(value, 0, Math.abs(value) >= 1000 ? 2 : 8)}`;
}

/** Monto en dólares (`$1.234,56`) o guaraníes (`₲ 8.123.456`). */
export function formatMoney(value: number, currency: 'USD' | 'PYG'): string {
  if (currency === 'PYG') {
    return formatGuarani(Math.round(value));
  }
  return Number.isFinite(value) ? `${value < 0 ? MINUS : ''}$${decimal(value, 2, 2)}` : '—';
}

/** Resultado con signo: `+$44,10`, `−₲ 758.200`. */
export function formatSignedMoney(value: number, currency: 'USD' | 'PYG'): string {
  if (!Number.isFinite(value)) {
    return '—';
  }
  const text = formatMoney(Math.abs(value), currency);
  const rounded = currency === 'PYG' ? Math.round(value) : Math.round(value * 100) / 100;
  return rounded > 0 ? `+${text}` : rounded < 0 ? `${MINUS}${text}` : text;
}

/** Fecha y hora de una operación: `19 dic 2026 10:05`. */
export function formatDateTime(value?: string | Date): string {
  const day = formatChartDay(value);
  return day ? `${day} ${formatTime(value)}` : '';
}

/** Valor para un `<input type="datetime-local">` en la hora local: `2026-12-19T22:05`. */
export function toLocalInput(value: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${value.getFullYear()}-${pad(value.getMonth() + 1)}-${pad(value.getDate())}T${pad(value.getHours())}:${pad(value.getMinutes())}`;
}

/**
 * Trazos SVG de varias series con la misma escala (para comparar valor y costo en un
 * mismo gráfico). Todas deben tener la misma cantidad de puntos.
 */
export function scaledPaths(series: number[][], width: number, height: number, padding = 2): string[] {
  const all = series.flat().filter((value) => Number.isFinite(value));
  if (all.length < 2) {
    return series.map(() => '');
  }
  const min = Math.min(...all);
  const max = Math.max(...all);
  const range = max - min || Math.abs(max) * 1e-6 || 1;
  const usable = height - padding * 2;
  return series.map((values) => {
    if (values.length < 2) {
      return '';
    }
    return values
      .map((value, index) => {
        const x = (index / (values.length - 1)) * width;
        const y = padding + usable - (((Number.isFinite(value) ? value : min) - min) / range) * usable;
        return `${index === 0 ? 'M' : 'L'}${x.toFixed(1)} ${y.toFixed(1)}`;
      })
      .join(' ');
  });
}
