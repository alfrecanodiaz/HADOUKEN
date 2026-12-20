// Prueba de navegador de las alertas, contra el backend local y los
// simuladores de cmd/simulador (sin cuentas de terceros). Recorre lo que hace
// una persona: crea una cuenta, activa las notificaciones, vincula Telegram,
// crea una alerta, pide un aviso de prueba y revisa que llegue a los dos
// simuladores. Al final mide el desborde horizontal a 1440 y 375 px.
//
// Pasos (README, «Prueba de navegador»):
//   1. cd backend && go run ./cmd/simulador
//   2. backend con las variables que imprime el simulador, ALLOW_SIGNUP=true y
//      una base descartable (DATABASE_PATH=/tmp/alertas-e2e.db)
//   3. node scripts/e2e/alertas.mjs [carpeta-de-capturas]
//
// Necesita Playwright (no es dependencia del proyecto): npm i -g playwright
// y NODE_PATH=$(npm root -g), o npx -p playwright node scripts/e2e/alertas.mjs.
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
let chromium;
try {
  ({ chromium } = require('playwright'));
} catch {
  console.error('Falta Playwright: npm i -g playwright y NODE_PATH=$(npm root -g)');
  process.exit(2);
}

const BASE = process.env.E2E_BASE_URL || 'http://127.0.0.1:8080';
const PUSH = process.env.E2E_PUSH_SIM || 'http://127.0.0.1:9100';
const BOT = process.env.E2E_TELEGRAM_SIM || 'http://127.0.0.1:9200';
const out = process.argv[2] || '';
const chatId = 4242 + Math.floor(Math.random() * 1000);

const fail = (message) => {
  throw new Error(message);
};
const json = async (url) => (await fetch(url)).json();

const browser = await chromium.launch();
try {
  const sub = await json(PUSH + '/_sim/subscription');
  const pushBefore = (await json(PUSH + '/_sim/messages')).length;
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
  await context.grantPermissions(['notifications'], { origin: BASE });
  // El Chromium de prueba no tiene servicio de push: la suscripción la da el simulador.
  await context.addInitScript((sub) => {
    let current = null;
    const fake = { endpoint: sub.endpoint, options: { applicationServerKey: null }, toJSON: () => sub, unsubscribe: async () => { current = null; return true; } };
    Object.defineProperty(Notification, 'permission', { get: () => 'granted' });
    Notification.requestPermission = async () => 'granted';
    PushManager.prototype.subscribe = async function () { current = fake; return fake; };
    PushManager.prototype.getSubscription = async function () { return current; };
  }, sub);
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  page.on('console', (m) => {
    if (m.type() !== 'error') return;
    const url = m.location().url || '';
    // Se ignoran los logos de CoinGecko (otro origen, pueden faltar sin red) y el
    // 401 de /session antes de entrar, que es la respuesta esperada sin cuenta.
    if (url && !url.startsWith(BASE)) return;
    if (url.endsWith('/api/v1/session') && m.text().includes('401')) return;
    errors.push(`${m.text()} (${url})`);
  });

  // Cuenta nueva (la base es descartable: se borra al terminar).
  await page.goto(BASE + '/');
  await page.getByRole('tab', { name: 'Crear cuenta' }).click();
  await page.fill('#username', `e2e-${Date.now()}@example.com`);
  await page.fill('#password', 'clave-de-prueba-larga');
  await page.getByRole('button', { name: 'Crear cuenta' }).click();
  await page.click('.topnav-links >> text=Alertas');
  await page.waitForSelector('text=Nueva alerta');

  // Canales: navegador y Telegram.
  await page.getByRole('button', { name: 'Activar en este navegador' }).click();
  await page.waitForSelector('text=Un navegador recibe tus avisos.');
  await page.getByRole('button', { name: 'Vincular Telegram' }).click();
  const link = await page.getByRole('link', { name: 'Abrir Telegram' }).getAttribute('href');
  const code = new URL(link).searchParams.get('start');
  await fetch(BOT + '/_sim/send', { method: 'POST', body: JSON.stringify({ chat_id: chatId, username: 'ana_py', text: '/start ' + code }) });
  await page.waitForSelector('text=Los avisos llegan al chat @ana_py', { timeout: 15000 });

  // Alerta de Bitcoin desde el formulario.
  await page.fill('app-alert-form input[name="asset"]', 'bitc');
  await page.click('app-alert-form .suggestions button >> nth=0');
  await page.getByRole('tab', { name: 'Baja de' }).click();
  await page.click('text=Sugerir 5 % abajo del valor de hoy');
  await page.waitForSelector('text=Así te llega');
  await page.getByRole('button', { name: 'Crear alerta' }).click();
  await page.waitForSelector('text=Listo, la alerta quedó activa.');

  // Aviso de prueba: tiene que llegar a los dos simuladores.
  await page.getByRole('button', { name: 'Mandarme un aviso de prueba' }).click();
  await page.waitForSelector('text=Listo: mandamos un aviso de prueba');
  const pushed = (await json(PUSH + '/_sim/messages')).slice(pushBefore);
  if (!pushed.some((m) => m.message.title === 'Aviso de prueba de Hadouken')) fail('el aviso de prueba no llegó al servicio de push');
  const told = (await json(BOT + '/_sim/messages')).filter((m) => m.chat_id === chatId);
  if (!told.some((m) => m.parse_mode === 'HTML' && m.plain.startsWith('Aviso de prueba de Hadouken'))) fail('el aviso de prueba no llegó a Telegram');

  // Desborde horizontal en las dos pestañas, a 1440 y 375 px.
  for (const width of [1440, 375]) {
    await page.setViewportSize({ width, height: 900 });
    for (const tab of ['Mis alertas', 'Historial de avisos']) {
      await page.getByRole('tab', { name: tab }).click();
      const { overflow, culprits } = await page.evaluate(() => {
        const limit = document.documentElement.clientWidth;
        const culprits = [...document.querySelectorAll('main *')].reverse()
          .filter((el) => el.getBoundingClientRect().right > limit + 0.5)
          .slice(0, 5)
          .map((el) => `${el.tagName.toLowerCase()}.${[...el.classList].join('.')} «${(el.textContent || '').trim().slice(0, 40)}»`);
        return { overflow: document.documentElement.scrollWidth - window.innerWidth, culprits };
      });
      if (overflow > 0) fail(`desborde de ${overflow} px en «${tab}» a ${width} px: ${culprits.join(' | ')}`);
    }
    if (out) await page.screenshot({ path: `${out}/alertas-${width}.png`, fullPage: true });
  }
  if (errors.length) fail('errores en la consola: ' + errors.join(' | '));
  console.log('OK: cuenta, navegador, Telegram, alerta y aviso de prueba por los dos canales; sin desborde a 1440 y 375 px');
} finally {
  await browser.close();
}
