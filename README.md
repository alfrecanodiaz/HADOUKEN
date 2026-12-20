# Agente Hadoken

Dashboard web de cotizaciones y métricas de mercado, con Angular en el frontend,
Go en el backend y Postgres (producción) o SQLite (desarrollo local) para cuentas, sesiones y series.

## Diseño

La interfaz sigue la guía [`DESIGN.md`](DESIGN.md) (dirección «Claro mercado», evolución de «Claro editorial»): tokens, tipografía,
componentes base, formato de números y checklist para cada PR de UI. Es obligatoria para todo cambio visual.

## Stack

- **Backend:** Go 1.24+, servidor HTTP REST, autenticación por cookie (bcrypt) con sesiones en la base,
  Postgres (pgx) o SQLite (modernc, sin CGO) con migraciones versionadas embebidas, logs con `log/slog`
- **Frontend:** Angular 22 (zoneless), SCSS con tokens de diseño, fuentes Inter y Space Grotesk servidas localmente, gráficos SVG
- **APIs de mercado:** CoinGecko (cripto, primario), Binance (cripto, respaldo automático), Frankfurter v1
  (BCE) y v2 (BCP, guaraní oficial), DolarPy, Cotizaciones Volpe y CriptoYa (casas de cambio y dólar cripto
  en guaraníes), alternative.me (miedo y codicia)

## Alcance y límites

- La fuente cripto consulta CoinGecko (API gratuita, o Pro si hay `COINGECKO_API_KEY`). Si CoinGecko
  corta a mitad de la paginación (rate limit) se conservan las páginas obtenidas; si falla por completo
  se usa Binance como respaldo, que solo actualiza precios de los activos ya conocidos (sin duplicarlos).
- La sincronización cripto está configurada cada 60 segundos.
- Los pares FX contra el dólar (BCE) se consultan a diario en Frankfurter v1.
- **Guaraní:** el tipo de cambio oficial del BCP llega por Frankfurter v2 (`/v2/rates?base=PYG&providers=BCP`)
  cada 6 horas; la primera vez se cargan unos 400 días de histórico. Se guarda en `fx_rates` como guaraníes
  por unidad (`provider = BCP`).
- **Casas de cambio:** cada 10 minutos (`EXCHANGE_REFRESH_MINUTES`) se leen DolarPy (dólar en casas y
  bancos, más BCP y DNIT como referencia), Volpe (USD, BRL, ARS y EUR por sucursal) y CriptoYa (USDT en
  guaraníes por exchange P2P). Se guardan en `exchange_quotes` con hora y fuente; solo se agrega una fila
  cuando cambia la compra o la venta. Un dato con más de 3 horas se marca como viejo y, si la otra fuente
  tiene la misma casa con dato fresco, se usa esa de respaldo. Cada fuente falla por separado y queda en
  el registro de eventos.
- **Historial de precios** (`price_history`, escalonado): un punto por minuto las últimas 24 h, uno por
  hora hasta 90 días y uno por día después. Una compactación cada hora deja el último punto de cada hora
  o día (la primera, al arrancar, recorre toda la tabla). `HISTORY_RETENTION_DAYS` borra los diarios más
  viejos; `0` (por defecto) los guarda sin límite.
- **Carga inicial del último año:** un worker pide, de a una moneda y con pausas
  (`HISTORY_BACKFILL_SECONDS`, 40 s por defecto), el año diario y los 90 días por hora a CoinGecko
  (`/coins/{id}/market_chart`, API pública sin clave). Primero las monedas cuya ficha alguien abrió, después
  el top `HISTORY_BACKFILL_TOP` (100) y una vez por semana vuelve a pedirlas para rellenar los huecos de
  cuando el servidor estuvo apagado. Si CoinGecko responde 429 o no tiene la moneda, usa las velas públicas
  de Binance (`/api/v3/klines` en `data-api.binance.vision`, par `SÍMBOLOUSDT`) y descarta el par si su
  precio difiere más de 15 % del actual. Lo propio nunca se pisa. El estado queda en `history_backfill`.
- La ficha muestra 24 h, 7 d, 30 d, 90 d y 1 año (a lo sumo 400 puntos repartidos en el tiempo) y nombra la
  fuente: «Hadouken», «Hadouken y CoinGecko» o «Hadouken y Binance». Si todavía no hay historial propio,
  usa la tendencia de 7 días del proveedor y lo aclara.
- El índice de miedo y codicia se consulta cada hora en alternative.me (gratuito, con atribución visible).
  La dominancia de BTC y ETH se calcula con las capitalizaciones guardadas.
- **Cuentas propias y favoritos:** con `ALLOW_SIGNUP=true` cualquiera puede crear una cuenta con correo y
  contraseña (bcrypt, 10 a 72 caracteres) y marcar favoritos. La cuenta del `.env` (`APP_USER`) sigue
  funcionando y es la única que ve el registro de eventos. Todavía no hay verificación de correo ni
  recuperación de contraseña (requieren un proveedor de correo).
- **Cartera** (`/cartera`): cada cuenta registra compras y ventas (`portfolio_tx`, precio por unidad en
  dólares o en guaraníes) y ve tenencias, costo promedio ponderado, resultado no realizado y realizado, en
  dólares o en guaraníes. Cada operación se pasa a la otra moneda con el dólar del BCP del día en que se hizo
  (antes del histórico guardado, con la tasa más vieja, y se avisa), así el resultado en ₲ incluye la
  variación del dólar. Cargar en guaraníes pide que haya al menos una tasa del BCP guardada. No se puede
  vender más de lo que se tenía en esa fecha ni borrar una compra que deje una venta posterior sin respaldo.
  El gráfico del valor (7 d, 30 d, 90 d, 1 año o todo) se arma con `price_history` y el dólar del BCP de
  cada momento; si una moneda todavía no tiene historial, usa el precio de la última operación. Máximo
  2000 operaciones por cuenta.
- **Alertas** (`/alertas` y tarjeta en la ficha): cada cuenta crea alertas de precio de una cripto (sube
  de, baja de o cambia un %) o de una divisa en guaraníes (USD, BRL, ARS, EUR con el dato oficial del BCP;
  las cuatro y USDT con la mejor venta o la mejor compra de las casas de cambio). Avisan por **Web Push**
  (claves VAPID propias, sin proveedor) y por **Telegram** (un bot de la Bot API). Las dos vías son
  gratis. Las evalúa el syncer después de cada sincronización, dentro del lock de los workers. Anti-spam:
  una alerta que avisó se vuelve a armar recién cuando el precio vuelve 0,5 % atrás, entre dos avisos de
  la misma alerta pasan 30 minutos como mínimo y una cuenta recibe como mucho 20 alertas por hora. Un dato
  de casas de más de 3 h no dispara avisos. Máximo 50 alertas y 10 navegadores por cuenta; los avisos se
  guardan 90 días. **Sin claves VAPID ni token de Telegram, la función queda oculta** (ver «Alertas» más
  abajo).
- En Render (plan free) la base SQLite se borra en cada deploy: por eso `render.yaml` deja
  `ALLOW_SIGNUP=false` hasta pasar a Postgres gestionado (`DATABASE_URL`).
- Los datos son informativos: no son asesoramiento financiero.

## API

| Ruta | Acceso | Qué hace |
| --- | --- | --- |
| `GET /healthz` | público | salud: 200 si la base responde (503 si no), motor y rol de los workers (`leader` o `standby`) |
| `POST /api/v1/login`, `GET /api/v1/session`, `POST /api/v1/logout` | público | sesión |
| `GET /api/v1/config`, `POST /api/v1/register` | público | registro (si `ALLOW_SIGNUP=true`) |
| `GET /api/v1/favorites`, `PUT/DELETE /api/v1/favorites/{id}` | sesión | favoritos |
| `GET /api/v1/dashboard` | sesión | resumen, FX del BCE, estado de sincronización |
| `GET /api/v1/assets?page&page_size&search&sort&favorites=1` | sesión | tabla cripto |
| `GET /api/v1/assets/{id}` | sesión | un activo (ficha `/moneda/{id}`); 404 si no existe |
| `GET /api/v1/assets/{id}/history?hours` | sesión | serie local (1 a 336 h), reducida a 400 puntos como máximo |
| `GET /api/v1/fx?provider=BCP` | sesión | última tasa por moneda (₲ por unidad) y la del día anterior |
| `GET /api/v1/fx/{moneda}/history?days=90` | sesión | serie diaria del BCP (7 a 3650 días) |
| `GET /api/v1/exchanges?currency=USD` | sesión | pizarra de casas (USD, BRL, ARS, EUR, USDT): compra, venta, hora, fuente, `stale`, mejor compra y mejor venta, referencias BCP y DNIT |
| `GET /api/v1/portfolio` | sesión | cartera: tenencias, totales en USD y ₲, operaciones (de la más nueva a la más vieja), dólar BCP de hoy |
| `GET /api/v1/portfolio/history?days=30` | sesión | valor y costo de la cartera en el tiempo (`days` 7, 30, 90, 365 o 0 = todo), en USD y ₲ |
| `POST /api/v1/portfolio/transactions` | sesión | agrega una compra o venta: `asset_id`, `side` (`buy`/`sell`), `quantity`, `price`, `currency` (`USD` por defecto o `PYG`), `executed_at` (RFC 3339), `note`; 409 si vende más de lo que tenía |
| `DELETE /api/v1/portfolio/transactions/{id}` | sesión | borra una operación propia; 409 si deja una venta sin respaldo |
| `GET /api/v1/alerts` | sesión | alertas de la cuenta con el valor actual de cada objetivo, estado de los canales (clave VAPID pública, navegadores suscriptos, Telegram vinculado) y límites; 404 si el servidor no tiene canales |
| `POST /api/v1/alerts` | sesión | crea una alerta: `target_kind` (`asset`/`currency`), `target` (id o moneda), `source` (`BCP`, `sell` o `buy`, solo divisas), `condition` (`above`, `below`, `change_pct`), `value`, `channels` (`push`, `telegram`); 400 si ya se cumple |
| `PATCH /api/v1/alerts/{id}`, `DELETE /api/v1/alerts/{id}` | sesión | pausa o reactiva (`{"active": false}`) y borra una alerta propia |
| `GET /api/v1/alerts/events`, `POST /api/v1/alerts/test` | sesión | historial de avisos (90 días) y aviso de prueba por los canales activos |
| `POST/DELETE /api/v1/push/subscriptions` | sesión | guarda o borra la suscripción de Web Push de un navegador (solo servicios de push conocidos: Google, Mozilla, Apple, Microsoft) |
| `POST/DELETE /api/v1/telegram/link` | sesión | enlace de un solo uso (15 min) `t.me/<bot>?start=<código>` para vincular Telegram, y desvincular |
| `GET /api/v1/events` | solo admin | registro del sistema |

Cualquier otra ruta bajo `/api/` responde 404 en JSON. El resto lo sirve el frontend: los archivos que
existen tal cual, y las rutas del SPA sin extensión (`/`, `/moneda/bitcoin`) reciben `index.html` sin caché
para que el router de Angular las resuelva; un `.js` o `.css` que no existe da 404. La CSP es la misma
en todas las respuestas.

## Rutas del frontend

| Ruta | Página |
| --- | --- |
| `/` | Inicio «Mercado» (anclas `#mercado`, `#resumen`, `#cripto`, `#divisas`) |
| `/moneda/{id}` | Ficha de una moneda: precio con su equivalente en guaraníes, gráfico de 24 h, 7 d, 30 d, 90 d y 1 año, cifras, rango de 24 h, conversor y variaciones |
| `/cartera` | Cartera: valor total en USD o ₲, resultado, gráfico del valor contra lo pagado, tenencias, operaciones, distribución y formulario para agregar compras y ventas |
| `/alertas` | Alertas: lista con estado (activa, pausada, ya avisó), historial de avisos, formulario «Nueva alerta» y canales (notificaciones de este navegador y Telegram). Solo aparece si el servidor tiene algún canal |

La app es una cáscara (`app.ts`: login, cabecera, pie) con un `router-outlet`. El estado compartido
(sesión, resumen, favoritos, BCP, buscador) vive en `market-store.ts` con signals; cada página carga sus
datos propios cuando cambia `tick` (actualización manual o automática cada minuto).

## Requisitos

- Go 1.24 o superior
- Node.js 24.15+ (o 22.22.3+) y npm — lo exige Angular CLI 22

## Base de datos

El backend elige el motor por configuración:

- **SQLite** (por defecto): `DATABASE_URL` vacía y el archivo en `DATABASE_PATH`. No hace falta instalar
  nada; sirve para desarrollo y pruebas.
- **Postgres**: `DATABASE_URL=postgres://…`. Es el motor de producción. En local:
  `docker compose up -d db` y `DATABASE_URL=postgres://hadouken:hadouken@127.0.0.1:5432/hadouken?sslmode=disable`.

Al arrancar se aplican las migraciones pendientes de `backend/internal/storage/migrations/<motor>/`
(archivos `NNNN_nombre.sql`, embebidos en el binario y registrados en `schema_migrations`). En Postgres
corren en una transacción con un advisory lock, así dos instancias que arrancan juntas no chocan. Para
cambiar el esquema agregá un archivo nuevo en las dos carpetas; nunca edites uno ya aplicado.

- **Sesiones:** se guardan en la tabla `sessions` (solo el hash SHA-256 del token), así sobreviven a
  reinicios y deploys y las comparten varias instancias. Las vencidas se borran una vez por día.
- **Workers:** las sincronizaciones corren en la instancia que tiene el advisory lock
  `hadouken:workers`; si hay otra, queda en espera y lo reintenta cada 30 s. Con SQLite siempre corren.
- **Neon:** usá la cadena de conexión **directa** (sin `-pooler`). El pooler de Neon trabaja en modo
  transacción y no admite advisory locks de sesión, que usan los workers.
- **Pruebas contra Postgres:** `TEST_DATABASE_URL=postgres://…/hadouken_test?sslmode=disable go test ./...`
  corre las pruebas de `storage` en Postgres (cada una en un esquema propio que se borra al final). Sin
  la variable corren en SQLite.

## Configuración local

1. Copiá `.env.example` como `.env`.
2. Configurá las variables en `.env` (ver ejemplo).
3. Instalá dependencias del frontend:

   ```powershell
   Set-Location frontend
   npm install
   ```

4. Iniciá el backend:

   ```powershell
   Set-Location backend
   go run ./cmd/server/
   ```

5. Iniciá Angular:

   ```powershell
   Set-Location frontend
   npm start
   ```

   Abrí `http://localhost:4200`.

## Alertas: Web Push y Telegram

Las dos vías son gratis y opcionales; con una alcanza para mostrar la función.

**Web Push.** Generá las claves una sola vez y guardalas en `.env` (o en las variables del servicio):

```bash
cd backend && go run ./cmd/vapid
```

Copiá `VAPID_PUBLIC_KEY` y `VAPID_PRIVATE_KEY`, y poné en `VAPID_SUBJECT` un `mailto:` o una URL `https://`
de contacto (los servicios de push lo usan si hay problemas). Si cambiás las claves, los navegadores tienen
que volver a activar las notificaciones. Web Push necesita HTTPS (o `localhost`). El service worker es
`frontend/public/sw.js` y solo muestra los avisos.

**Telegram.** Crear el bot es abrir una cuenta de terceros: lo decide y lo hace el dueño del proyecto.

1. En Telegram, abrí [@BotFather](https://t.me/BotFather) y mandá `/newbot`.
2. Elegí el nombre visible (por ejemplo «Hadouken alertas») y un usuario que termine en `bot`.
3. BotFather responde con el token: va en `TELEGRAM_BOT_TOKEN` (nunca en el repositorio ni en el chat).
4. Opcional: `/setdescription` y `/setuserpic` en BotFather, y `PUBLIC_BASE_URL` (por ejemplo
   `https://tu-dominio`) para que los mensajes traigan el enlace a la moneda.

El backend lee los mensajes del bot con `getUpdates` (no hace falta webhook ni URL pública): `/start
<código>` vincula el chat con la cuenta que generó el enlace y `/stop` lo desvincula. Si la persona bloquea
el bot o el navegador anula la suscripción, se desvincula solo.

**Probar sin cuentas de terceros.** `go run ./cmd/simulador` levanta una Bot API y un servicio de push
falsos (`127.0.0.1:9200` y `:9100`); arrancá el backend con las variables que imprime. Para simular que
alguien le escribe al bot: `curl -X POST localhost:9200/_sim/send -d '{"chat_id":1,"username":"ana","text":"/start CODIGO"}'`.
Lo enviado se ve en `GET :9200/_sim/messages` y los avisos push ya descifrados en `GET :9100/_sim/messages`.
`WEB_PUSH_EXTRA_HOSTS` es solo para esto: en producción va vacía.

**Cómo está armado.** El motor (`internal/alerts`) decide cuándo avisar y redacta el aviso una sola vez
(`notify.Notice`: título, detalle, fuente, ruta y etiqueta). Cada canal implementa la interfaz `Channel`
(`Name`, `Reachable`, `Send`) y traduce el aviso con su plantilla: `notify.PushPayload` arma el JSON que lee
el service worker y `notify.TelegramHTML` el mensaje del bot (título en negrita, fuente y enlace, con
`parse_mode` HTML). El `Dispatcher` reparte por los canales de la
alerta, reintenta una vez si el servicio pide esperar hasta 5 s (HTTP 429) y deja un registro por canal en
`alert_events`. Un canal nuevo (correo, WhatsApp) solo suma su plantilla y su `Channel`.

**Simuladores fieles a la documentación.** `internal/notify/notifytest` responde como los servicios reales:
el de push exige `TTL`, valida `Urgency` y `Topic` ([RFC 8030](https://www.rfc-editor.org/rfc/rfc8030)),
descifra `aes128gcm` ([RFC 8291](https://www.rfc-editor.org/rfc/rfc8291)), verifica la firma VAPID y que la
clave sea la de la suscripción ([RFC 8292](https://www.rfc-editor.org/rfc/rfc8292)), rechaza cuerpos de más de
4096 bytes (413) y puede simular 410 y 429. El de Telegram sigue la [Bot API](https://core.telegram.org/bots/api):
token equivocado 401, `chat_id` obligatorio, texto de 1 a 4096 caracteres contados en UTF-16, HTML solo con las
etiquetas permitidas y `<`, `>`, `&` escapados, «chat not found» para quien nunca le escribió al bot, 403 si lo
bloqueó, `offset` de `getUpdates` que confirma y descarta, 409 con webhook activo o con dos lectores a la vez y
429 con `retry_after`.

### Pruebas con los servicios reales

Hay pruebas que hablan con los servicios de verdad. Leen variables del entorno o del `.env` de la raíz
(placeholders vacíos en `.env.example`) y se saltean si falta alguna, así que `go test ./...` nunca las necesita.

| Prueba | Variables | De dónde salen |
| --- | --- | --- |
| `TestLiveTelegram` | `TELEGRAM_BOT_TOKEN`, `E2E_TELEGRAM_CHAT_ID` (y `PUBLIC_BASE_URL` si querés el enlace) | Escribile algo al bot y buscá `message.chat.id` en `https://api.telegram.org/bot<TOKEN>/getUpdates`, con el backend apagado (Telegram admite un solo lector) |
| `TestLiveWebPush` | `E2E_WEBPUSH_SUBSCRIPTION`, `VAPID_PUBLIC_KEY`, `VAPID_PRIVATE_KEY`, `VAPID_SUBJECT` | Con la app abierta y las notificaciones activadas, en la consola del navegador: `JSON.stringify((await (await navigator.serviceWorker.ready).pushManager.getSubscription()).toJSON())` |

```bash
cd backend && go test ./internal/notify -run Live -v
```

### Prueba de punta a punta y de navegador

`go test ./internal/e2e` levanta la API, la base, el motor con el worker de Telegram y los dos simuladores,
todo por HTTP: activa el navegador, vincula Telegram con `/start`, crea alertas, hace cruzar el precio,
simula 429, `/stop` y una suscripción vencida, y revisa el historial.

El guion de navegador recorre lo mismo desde la interfaz y mide el desborde a 1440 y 375 px. Necesita
Playwright (no es dependencia del proyecto: `npm i -g playwright` y `NODE_PATH=$(npm root -g)`):

```bash
cd backend && go run ./cmd/simulador          # en una terminal
# en otra: backend con las variables que imprime el simulador, ALLOW_SIGNUP=true y DATABASE_PATH=/tmp/alertas-e2e.db
node scripts/e2e/alertas.mjs /tmp/capturas    # desde la raíz; la carpeta de capturas es opcional
```

Al terminar borrá la base descartable (`rm /tmp/alertas-e2e.db*`): ahí quedan las cuentas de prueba.

## Acceso

- **URL:** http://127.0.0.1:8080/ (backend sirviendo el build) o http://localhost:4200 (`npm start`)
- **Usuario:** el valor de `APP_USER` en `.env` (por defecto `JOS`)
- **Contraseña:** el valor de `APP_PASSWORD` en `.env`. No hay contraseña por defecto: el backend
  no arranca si no está definida.

## Despliegue en Render

El servicio se construye con el `Dockerfile` de la raíz del repositorio. En
Render seleccioná la rama `riu`, la región Virginia y dejá vacío **Root
Directory**; **Dockerfile Path** debe ser `./Dockerfile`. También podés crear
un Blueprint desde `render.yaml`.

Configurá `APP_PASSWORD` como secreto nuevo y único (mínimo 16 caracteres).
`COINGECKO_API_KEY` es opcional; sin ella se usa el respaldo de Binance. No
definas `PORT`: Render lo proporciona y el backend lo escucha automáticamente.
El endpoint de salud es `/healthz`.

El plan Free sirve para probar, pero el servicio se suspende tras 15 minutos
sin tráfico y su sistema de archivos es efímero; el historial SQLite puede
perderse al suspender, reiniciar o volver a desplegar. Para conservarlo,
configurá `DATABASE_URL` con un Postgres gestionado (ver `docs/PLAN.md` § 2) y
`LOG_FORMAT=json`.

## Registro

- La tabla `events` conserva eventos de autenticación, sincronización, cotizaciones y pares FX (la ve el
  administrador).
- Los logs del proceso salen por stdout con `log/slog`: una línea por pedido a `/api/` (método, ruta sin
  query string, estado y duración) y los eventos de los workers. `LOG_FORMAT=json` para producción.
- Las API keys, contraseñas, cookies y tokens nunca se registran.
