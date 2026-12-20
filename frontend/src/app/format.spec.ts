import {
  formatMoment,
  formatChartDay,
  NBSP,
  buildHeadline,
  formatCount,
  formatCompact,
  formatPercent,
  formatPrice,
  linePath,
  trendClass,
  trendDirection,
  formatAbsPercent,
  formatShare,
  gaugePoint,
  formatGuarani,
  formatDayMonth,
  changePercent,
  parseDecimal,
  formatQuantity,
  formatMoney,
  formatSignedMoney,
  formatDateTime,
  toLocalInput,
  scaledPaths,
} from './format';

const plain = (text: string) => text.replaceAll(NBSP, ' ');

describe('format', () => {
  it('formatea precios en es-PY', () => {
    expect(formatPrice(46980)).toBe('$46.980,00');
    expect(formatPrice(0.9994)).toBe('$0,9994');
  });

  it('abrevia montos sin usar B', () => {
    expect(plain(formatCompact(1.81e12))).toBe('$1,81 billones');
    expect(plain(formatCompact(164.68e9))).toBe('$164,7 mil M');
    expect(plain(formatCompact(804.5e6))).toBe('$804,5 M');
  });

  it('formatea porcentajes con signo y espacio', () => {
    expect(plain(formatPercent(7.87))).toBe('+7,87 %');
    expect(plain(formatPercent(-22.61))).toBe('−22,61 %');
    expect(plain(formatPercent(0))).toBe('0,00 %');
  });

  it('cuenta sin decimales', () => {
    expect(formatCount(4)).toBe('4');
    expect(formatCount(1334)).toBe('1.334');
  });

  it('elige el chip según la variación', () => {
    expect(trendClass(1)).toBe('chip-up');
    expect(trendClass(-1)).toBe('chip-down');
    expect(trendClass(0.001)).toBe('chip-flat');
  });

  it('arma el titular con los datos', () => {
    const headline = buildHeadline('Bitcoin', 7.87, -22.61);
    expect(plain(`${headline.name} ${headline.verb} ${headline.day}${headline.rest}`)).toBe(
      'Bitcoin sube 7,87 % hoy, pero sigue 22,6 % abajo en la semana.',
    );
    const down = buildHeadline('Ethereum', -3.1, -10);
    expect(plain(`${down.verb} ${down.day}${down.rest}`)).toBe('baja 3,10 % hoy y acumula 10,0 % de baja en la semana.');
  });

  it('no separa el número de su unidad', () => {
    expect(formatPercent(1)).toContain(NBSP + '%');
    expect(formatCompact(2e9)).toContain(NBSP + 'mil' + NBSP + 'M');
  });

  it('genera trazos SVG', () => {
    expect(linePath([1, 2], 100, 10, 0)).toBe('M0.0 10.0 L100.0 0.0');
    expect(linePath([1], 100, 10)).toBe('');
  });

  it('separa dirección y valor de una variación para el triángulo', () => {
    expect(trendDirection(2.18)).toBe('up');
    expect(trendDirection(-0.004)).toBe('flat');
    expect(trendDirection(-19.08)).toBe('down');
    expect(formatAbsPercent(-19.08)).toBe(`19,08${NBSP}%`);
    expect(formatShare(52.76)).toBe(`52,8${NBSP}%`);
  });

  it('ubica la aguja del medidor', () => {
    expect(gaugePoint(0)).toEqual({ x: 10, y: 62 });
    expect(gaugePoint(50)).toEqual({ x: 60, y: 12 });
    expect(gaugePoint(100)).toEqual({ x: 110, y: 62 });
  });

  it('formatea guaraníes sin decimales y con espacio duro', () => {
    expect(formatGuarani(6312.61)).toBe(`₲${NBSP}6.313`);
    expect(plain(formatGuarani(6312))).toBe('₲ 6.312');
    expect(plain(formatGuarani(1250000))).toBe('₲ 1.250.000');
    expect(plain(formatGuarani(5.234))).toBe('₲ 5,23');
    expect(formatGuarani(Number.NaN)).toBe('—');
  });

  it('formatea el día publicado sin correrse de zona', () => {
    expect(formatDayMonth('2026-12-04')).toBe('4 de diciembre');
    expect(formatDayMonth('')).toBe('');
  });

  it('calcula la variación diaria', () => {
    expect(changePercent(110, 100)).toBeCloseTo(10);
    expect(changePercent(110)).toBe(0);
  });

  it('formatea el momento de una cotización', () => {
    const now = new Date(2026, 11, 19, 22, 30);
    expect(formatMoment(new Date(2026, 11, 19, 22, 24), now)).toBe('hoy 22:24');
    expect(formatMoment(new Date(2026, 11, 12, 9, 5), now)).toBe('12\u00a0dic 09:05');
    expect(formatMoment('no es fecha', now)).toBe('');
  });

  it('formatea el día de un punto en rangos largos', () => {
    expect(formatChartDay(new Date(2025, 11, 12, 9, 5))).toBe('12\u00a0dic\u00a02025');
    expect(formatChartDay('no es fecha')).toBe('');
  });

  it('lee números escritos en es-PY o con punto decimal', () => {
    expect(parseDecimal('0,5')).toBe(0.5);
    expect(parseDecimal('1.445,17')).toBe(1445.17);
    expect(parseDecimal('0.05')).toBe(0.05);
    expect(parseDecimal('1.500')).toBe(1500);
    expect(parseDecimal('12.000.000')).toBe(12000000);
    expect(parseDecimal('1.5')).toBe(1.5);
    expect(parseDecimal('$90.000')).toBe(90000);
    expect(parseDecimal(' 3 ')).toBe(3);
    expect(parseDecimal('')).toBeNaN();
    expect(parseDecimal('abc')).toBeNaN();
    expect(parseDecimal('1,2,3')).toBeNaN();
    expect(parseDecimal('-1')).toBeNaN();
  });

  it('formatea cantidades, montos y resultados', () => {
    expect(formatQuantity(0.05)).toBe('0,05');
    expect(formatQuantity(1200)).toBe('1.200');
    expect(formatQuantity(0.00012345)).toBe('0,00012345');
    expect(formatMoney(1234.5, 'USD')).toBe('$1.234,50');
    expect(formatMoney(8123456.4, 'PYG')).toBe(`₲${NBSP}8.123.456`);
    expect(formatSignedMoney(44.1, 'USD')).toBe('+$44,10');
    expect(formatSignedMoney(-758.2, 'USD')).toBe('−$758,20');
    expect(formatSignedMoney(-758200, 'PYG')).toBe(`−₲${NBSP}758.200`);
    expect(formatSignedMoney(0, 'USD')).toBe('$0,00');
  });

  it('formatea la fecha de una operación y el valor del campo de fecha', () => {
    const date = new Date(2026, 11, 19, 22, 5);
    expect(formatDateTime(date)).toBe(`19${NBSP}dic${NBSP}2026 22:05`);
    expect(toLocalInput(date)).toBe('2026-12-19T22:05');
  });

  it('escala varias series con la misma regla', () => {
    const [value, cost] = scaledPaths([[0, 10], [5, 5]], 100, 10, 0);
    expect(value).toBe('M0.0 10.0 L100.0 0.0');
    expect(cost).toBe('M0.0 5.0 L100.0 5.0');
    expect(scaledPaths([[1]], 100, 10)).toEqual(['']);
  });
});
