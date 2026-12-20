# Plan de infraestructura, datos y dependencias · Hadouken

Actualizado: 19 de diciembre de 2026 · rama `ken`

**En una frase:** pasar de un panel privado que duerme en el plan gratuito de Render a un servicio
siempre encendido con Postgres gestionado, cuentas propias con Google y Facebook, y cotizaciones
del guaraní con fuente oficial (BCP) más las pizarras de las casas de cambio.

## 1. Decisiones que necesitamos de vos

| # | Decisión | Recomendación | Costo estimado |
| --- | --- | --- | --- |
| 1 | Plan del servicio web en Render | **Starter** (no se duerme; hoy el gratuito se apaga a los 15 min sin tráfico y deja de sincronizar) | ≈ US$ 7/mes (confirmar en render.com/pricing) |
| 2 | Base de datos | **Revisar (ver § 2, «Costo real de la base»).** Con sincronización cada 60 s la base nunca se duerme: Neon gratis se queda sin cómputo a mitad de mes. Opciones: Render Postgres `0.1c-256mb` o Neon Launch | Render ≈ US$ 6,30/mes · Neon Launch ≈ US$ 19/mes |
| 3 | Login social | **Google y Facebook** con nuestras cuentas de desarrollador (ver § 5) | US$ 0 |
| 4 | Correo transaccional | **Resend** (3.000 correos/mes gratis, 100 por día) | US$ 0 al inicio |
| 5 | Dominio propio | Necesario para correo, Facebook y verificación de Google | ≈ US$ 10–40/año según dominio |

Con 1 y 2 resueltos se puede activar `ALLOW_SIGNUP=true` en producción. El código de la fase 3 ya está
listo: el deploy solo necesita `DATABASE_URL` y `LOG_FORMAT=json` en Render.

## 2. Infraestructura

### Hoy

- Un solo contenedor Docker en Render (plan gratuito): Go sirve la API, el frontend compilado y corre
  las sincronizaciones en segundo plano.
- SQLite en el disco del contenedor: **se pierde en cada deploy** y el servicio se duerme sin tráfico,
  así que no hay historial ni sincronización continua.

### Opciones evaluadas

| Opción | Pros | Contras |
| --- | --- | --- |
| A. Render Starter + disco persistente + SQLite | Mínimo cambio de código; disco a US$ 0,25/GB-mes | Con disco **no hay deploys sin corte** y el servicio queda limitado a una instancia; backups a cargo nuestro |
| B. Render Starter + Neon Postgres | Deploys sin corte, backups y ramas de base para pruebas, escala a más instancias | Con sincronización cada 60 s el plan gratuito no alcanza (≈ US$ 19/mes en Launch, ver abajo). Migrar el almacenamiento de SQLite a Postgres (una tanda de trabajo) |
| **C. Render Starter + Render Postgres (recomendada desde el 19/12/2026)** | Todo en un proveedor y en la misma red; deploys sin corte; `0.1c-256mb` a US$ 6/mes | La base gratuita vence a los 30 días; el plan pago tiene costo fijo desde el día uno; sin ramas de base |
| D. Supabase Postgres | Incluye auth y almacenamiento | El plan gratuito pausa el proyecto tras una semana con poca actividad; 500 MB |

### Costo real de la base (verificado el 19/12/2026)

Al implementar la fase 3 revisamos los números contra las páginas oficiales:

- **Neon Free:** 100 CU-hora por proyecto y por mes; la base se suspende tras 5 min de inactividad y esto
  no se puede desactivar; si se agotan las horas, la base queda suspendida hasta el mes siguiente
  ([límites](https://neon.com/docs/introduction/free-plan)). Nuestros workers escriben cada 60 s, así que la
  base no se suspende nunca: 0,25 CU × 730 h ≈ **182 CU-hora por mes**, casi el doble del cupo. Se cortaría
  hacia el día 16.
- **Neon Launch:** US$ 0,106 por CU-hora y US$ 0,35 por GB-mes, sin mínimo
  ([precios](https://neon.com/pricing)) → 182 × 0,106 ≈ **US$ 19/mes** más almacenamiento.
- **Render Postgres:** plan `0.1c-256mb` a **US$ 6/mes** más US$ 0,30 por GB ([precios](https://render.com/pricing)).
  Misma región que el servicio web (red privada, sin salir a internet). La base gratuita de Render vence a
  los 30 días, así que no sirve para producción.
- **Neon pooler:** usa PgBouncer en modo transacción y **no admite advisory locks de sesión**; los workers
  y las migraciones tienen que usar la conexión directa (sin `-pooler`)
  ([pooling](https://neon.com/docs/connect/connection-pooling)).

**Nueva recomendación:** Render Starter (US$ 7) + Render Postgres `0.1c-256mb` (≈ US$ 6,30 con 1 GB) ≈
**US$ 13,30/mes**, todo en un proveedor. Neon queda como alternativa si preferimos ramas de base para
pruebas (US$ 19/mes) o si bajamos la frecuencia de sincronización. El código no depende del proveedor:
solo cambia `DATABASE_URL`.

### Estructura del servicio (opción B)

```
                 ┌──────────────── Render (Starter, Docker) ────────────────┐
 navegador ──▶   │  Go: API REST + estáticos Angular                         │
                 │   ├─ auth: sesiones en Postgres, Google, Facebook, correo │
                 │   ├─ API: mercado, divisas, favoritos, alertas, cartera   │
                 │   └─ workers (goroutines con lock en Postgres):           │
                 │        mercado (60 s) · BCP (diario) · casas (10 min)     │
                 │        indicadores (1 h) · alertas · limpieza             │
                 └──────────────┬───────────────────────────────────────────┘
                                │ DATABASE_URL (TLS)
                         Neon Postgres (rama main + rama preview)
```

- **Un solo binario** sigue siendo lo correcto para nuestro tamaño. Los workers usan un *advisory lock*
  de Postgres para que, si un día corren dos instancias, solo una sincronice. *Hecho.*
- **Sesiones en la base** (solo el hash del token), sobreviven a reinicios y deploys. *Hecho.*
- **Migraciones versionadas** propias, embebidas en el binario y corridas al arrancar. *Hecho.*
- **Desarrollo local:** SQLite por defecto o Postgres en Docker (`docker compose up -d db`). *Hecho.*
- **Observabilidad:** logs estructurados (`log/slog`), `/healthz` con la base y el rol de los workers. *Hecho*;
  falta configurar las alertas de Render por caída al desplegar.

**Implementado (19/12/2026, rama `ken`):** `backend/internal/storage` habla con Postgres (pgx) o SQLite según
`DATABASE_URL`. Las mismas consultas sirven para los dos motores (marcadores `?` adaptados a `$n`, horas en
`timestamptz` o texto RFC 3339 recortadas a microsegundos, `ILIKE` en Postgres). Migraciones en
`storage/migrations/{postgres,sqlite}/` con el esquema completo de § 3; las tablas de alertas, identidades y
cartera ya existen aunque todavía no tengan pantallas. El índice de miedo y codicia se guarda en
`indicators`. Probado contra Postgres 16 local: las pruebas de `storage` pasan en los dos motores, dos
instancias arrancan a la vez sin chocar en las migraciones, solo una toma los workers, la otra lo toma a
los 30 s si la primera se cae o pierde la conexión, y una sesión iniciada en una instancia vale en la otra.
**Sin desplegar:** `render.yaml` sigue igual hasta que decidas la base (§ 1, decisión 2).

## 3. Base de datos (esquema propuesto)

| Tabla | Contenido | Retención |
| --- | --- | --- |
| `users` | correo, hash de contraseña (opcional), nombre, verificado | — |
| `identities` | proveedor (`google`, `facebook`, `password`), id del proveedor, usuario | — |
| `sessions` | token hasheado, usuario, vencimiento, agente | 30 días |
| `favorites` | usuario, activo | — |
| `alerts` | usuario, activo o moneda, fuente (`BCP`, `sell`, `buy` para divisas), condición, valor, referencia de «cambia %», canales, activa, armada. En uso desde la fase 6 | — |
| `alert_events` | cada aviso por canal: hora, valor, texto, entregado o error | 90 días |
| `push_subscriptions` | navegadores suscriptos a Web Push (endpoint y claves), máximo 10 por cuenta | hasta que el navegador la anule |
| `telegram_links`, `telegram_link_codes` | chat de Telegram de cada cuenta y códigos de vinculación de un solo uso (15 min) | — |
| `worker_state` | valores chicos de los workers (último mensaje leído del bot) | — |
| `assets` | último dato por activo (como hoy) | — |
| `price_history` | serie por activo: 1 punto/min las últimas 24 h, 1/hora hasta 90 días, 1/día después | escalonada |
| `fx_rates` | proveedor (`BCP`, `ECB`), base, moneda, tasa, fecha | completa (diaria) |
| `exchange_quotes` | casa, sucursal, moneda, compra, venta, hora del dato, fuente (`dolarpy`, `volpe`) | 1 año |
| `indicators` | miedo y codicia, dominancia, por fecha | completa |
| `portfolio_tx` | usuario, activo, compra/venta, cantidad, precio por unidad, moneda del precio (`USD` o `PYG`), fecha, nota. En uso desde la fase 7 | — |
| `events` | registro del sistema | 30 días |

## 4. Dependencias por funcionalidad

Estado: **verificado** = lo consultamos en vivo el 7/12/2026; **documentado** = según la documentación
oficial; **a confirmar** = dato de terceros o sin acceso.

### Guaraní y divisas

| Proveedor | Qué da | Acceso | Estado | Uso propuesto |
| --- | --- | --- | --- | --- |
| **Frankfurter v2, proveedor BCP** (`api.frankfurter.dev/v2/rates?providers=BCP`) | Tipo de cambio referencial del BCP para 26 monedas (USD, ARS, BRL, EUR, UYU, CLP…) e **histórico diario desde 2001** | Público, sin clave | Verificado: USD→PYG 6.312,61 al 4/12 | **Fuente oficial principal** del guaraní, gráficos históricos y conversor |
| **DolarPy** (`dolar.melizeche.com/api/1.0/`) | Compra y venta del dólar en 11 casas y bancos (Chaco, Maxi, Alberdi, Bonanza, Continental, Familiar, GNB, La Moneda, Mundial, MyD), BCP y DNIT (ex SET) | Público, sin clave; código Apache-2.0 | Verificado | Pizarra de casas para el dólar y referencia DNIT |
| **Cotizaciones Volpe** (`cotizaciones.volpe.com.py/api/exchange/{moneda}`) | Compra y venta **por sucursal** (con dirección, teléfono, horario y coordenadas) en 25 monedas; actualiza cada 10 min | Público, sin clave; código MIT | Verificado | Casas para monedas distintas del dólar y **mapa de sucursales** |
| **CriptoYa** (`criptoya.com/api/usdt/pyg/…`) | USDT y BTC en guaraníes por exchange P2P (Binance, OKX, Bybit, El Dorado…) | Público | Verificado | «Dólar cripto» en guaraníes |
| Frankfurter v1 (BCE) | 30+ monedas contra el euro | Público | Verificado (lo usamos hoy) | Respaldo para monedas que el BCP no publica |
| ComparaCambios, DolarApi (Paraguay) | — | — | No respondieron | Descartados por ahora |

**Implementado (19/12/2026, rama `ken`):** clientes en `backend/internal/market/guarani.go`, pizarra en
`board.go`, tablas `fx_rates` (con `provider`) y `exchange_quotes` en `storage/guarani.go`, endpoints
`/api/v1/fx`, `/api/v1/fx/{moneda}/history` y `/api/v1/exchanges`, y sección «Guaraní» en el inicio. Los
parsers se prueban con respuestas reales guardadas el 19/12/2026 (`backend/internal/market/testdata/live_*`)
y con ejemplos armados para los casos borde.

**Verificado en vivo el 19/12/2026:** Frankfurter v2 BCP (25 monedas, USD→PYG 6.241,03 al 18/12; histórico
con `from` de un año: 6.994 filas), DolarPy (12 entradas; `updated` en hora local; no actualiza los fines de
semana, así que el sábado quedó como dato viejo y Volpe hizo de respaldo), Volpe (USD 77 sucursales, BRL 76,
ARS 75, EUR 77; fechas ISO con `Z`; incluye al BCP como «Banco Central del Paraguay (Cotización
referencial)», que se trata como referencia) y CriptoYa USDT/PYG (Binance, OKX, Bybit, El Dorado, BingX y
x4t, con `totalAsk`/`totalBid`). Los nombres de bancos difieren entre fuentes («gnbfusion» y «Banco GNB»):
se unifican en `HouseKey`.

Las fuentes comunitarias (DolarPy, Volpe) leen las páginas de cada casa: guardamos cada dato con su hora
y su fuente, mostramos «dato viejo» si pasan 3 h y usamos la otra fuente como respaldo. Antes de un uso
comercial conviene escribirles a los autores.

### Mercado cripto

| Proveedor | Qué da | Acceso y límites | Estado | Uso |
| --- | --- | --- | --- | --- |
| **CoinGecko** | Precios, capitalización, sparklines, histórico (`market_chart`, `ohlc`), datos globales | Sin clave: ~5 llamadas/min compartidas por IP, sin cupo mensual publicado. Demo gratis (con cuenta): 10.000 llamadas/mes, 100/min según la guía de errores, histórico solo del último año | Documentado (usamos la API pública sin clave) | Fuente principal. Los planes pagos quedaron descartados (19/12/2026). La clave Demo no alcanza para el mercado cada 60 s (≈ 43.000 llamadas/mes), pero sí para la carga del historial (`COINGECKO_DEMO_API_KEY`, opcional) |
| Binance | Precios por ticker y velas (`/api/v3/klines`, hasta 1000 por llamada) | Público, sin clave. `data-api.binance.vision` es el dominio oficial solo de datos de mercado | Verificado en vivo (20/12/2026) | Respaldo de precios y del historial largo |
| alternative.me | Miedo y codicia | Público, atribución | Verificado (integrado) | Widget |

#### Historial largo (fase 5, 19/12/2026)

Cuánto cuesta en llamadas: cada moneda pide 2 llamadas a CoinGecko (`days=365&interval=daily` y
`days=90`, que viene por hora) separadas por 20 s, y una moneda cada 40 s. Son ~2 llamadas por minuto más
la del mercado: queda debajo de las ~5 por minuto de la API sin clave. El top 100 se carga en ~70 minutos
(200 llamadas) y el relleno semanal suma ~800 llamadas por mes. Si CoinGecko responde 429, descansa 5
minutos y esa moneda sale de Binance (4 llamadas: 365 velas diarias y 2160 horarias en tres tandas).

- **Verificado en vivo (20/12/2026):** `market_chart` sin clave devolvió 366 puntos diarios (00:00 UTC) con
  `days=365&interval=daily` y 2161 horarios con `days=90`; `data-api.binance.vision/api/v3/klines` responde
  sin clave. El worker cargó bitcoin y ethereum desde CoinGecko (2412 puntos cada uno). Con pausas de 15 s
  (más rápido que los 40 s por defecto) CoinGecko respondió 429 a la tercera moneda: el límite sin clave es
  real y la pausa por defecto hace falta. Tether no tiene par en Binance (`USDTUSDT`) y queda solo con el
  historial propio. Además: compactación en SQLite y Postgres 16, cola, respaldo y ficha a 1440 y 375 px.
- **Documentado:** granularidad automática de `market_chart` (1 día: 5 min; 2 a 90 días: por hora; más de
  90: diaria a las 00:00 UTC); el plan Demo limita el histórico al último año; la API sin clave da ~5
  llamadas/min por IP; Demo, 10.000 llamadas/mes. `data-api.binance.vision` sirve `/api/v3/klines` y
  `/api/v3/ticker/24hr` sin clave.
- **A confirmar en producción:** cuántos 429 da la API sin clave desde la IP compartida de Render; si
  `data-api.binance.vision` responde desde Virginia (Binance bloquea IPs de EE. UU. con HTTP 451 en
  `api.binance.com`; el respaldo de precios ya usa el dominio de datos por eso).

### Cuentas, avisos y contenido

| Necesidad | Proveedor | Acceso y límites | Estado |
| --- | --- | --- | --- |
| Login con Google | Google Identity (OAuth 2.0 / OpenID Connect) | Gratis. Con los alcances `openid email profile` no hace falta verificación completa; mostrar nombre y logo pide verificación de marca (2–3 días hábiles) | Documentado |
| Login con Facebook | Facebook Login (Meta for Developers) | Gratis. `email` y `public_profile` no requieren revisión; sí piden URL de política de privacidad y una URL o callback de **borrado de datos** | Documentado |
| Correo (verificación, recuperación, alertas) | **Resend** | 3.000/mes gratis (100/día); Pro US$ 20/mes por 50.000 | Documentado (terceros coinciden) |
| Notificaciones web | Web Push (claves VAPID, service worker): RFC 8291 y RFC 8292. En iPhone y iPad solo con la app agregada a la pantalla de inicio (iOS 16.4+) | Gratis, sin proveedor | **En uso (fase 6).** Cifrado verificado con el ejemplo del apéndice A de RFC 8291; envío probado contra un servicio simulado que sigue RFC 8030/8291/8292. Prueba real lista (`TestLiveWebPush`), a correr cuando haya claves y una suscripción de un navegador |
| Alertas por Telegram | Telegram Bot API (`getUpdates`, `sendMessage`) | Gratis; crear el bot pide una cuenta de Telegram (@BotFather) | **En uso (fase 6)**, documentado y probado con una Bot API simulada que sigue la documentación oficial; prueba real lista (`TestLiveTelegram`); falta crear el bot real (decisión del dueño) |
| Alertas por WhatsApp | WhatsApp Business Platform (Meta) | Pago por plantilla; tarifa de Paraguay a confirmar en la tabla de Meta | A confirmar |
| Noticias cripto | CryptoPanic API | Plan gratuito con token, 5 req/s; una modalidad pide «Powered by CryptoPanic» | A confirmar |
| Noticias locales | RSS de medios (solo titular y enlace) | Gratis; revisar términos de cada medio | A investigar |

### Legal

- **Ley 7593/2025 de Protección de Datos Personales:** promulgada el 27/11/2025, entra en vigencia a fines
  de 2027 (falta reglamentación). Igual conviene cumplirla desde el inicio: política de privacidad, términos,
  consentimiento, exportar y borrar datos.
- Facebook exige la política de privacidad y el borrado de datos **antes** de abrir el login al público.
- Aviso permanente: «Datos informativos, no asesoramiento financiero».

### Alertas (fase 6)

**Implementado (20/12/2026, rama `ken`):** paquete `backend/internal/alerts` (evaluación y anti-spam) y
`backend/internal/notify` (Web Push con cifrado aes128gcm y firma VAPID propios, solo con la biblioteca
estándar de Go, y cliente de la Bot API de Telegram). El syncer evalúa las alertas de cripto después de cada
sincronización de mercado y las de divisas después del BCP y de las casas, siempre dentro del advisory
lock de los workers; el bot de Telegram (long polling) también corre ahí. Anti-spam: una alerta que avisó
se desarma y se vuelve a armar cuando el precio vuelve 0,5 % atrás; 30 minutos mínimo entre avisos de la
misma alerta; 20 alertas por hora por cuenta; un dato de casas viejo (más de 3 h) no dispara. «Cambia %»
cuenta desde el valor al crearla (o al reactivarla) y, tras avisar, desde el nuevo valor. Una alerta que ya
se cumple al crearla se rechaza. Las suscripciones push solo se aceptan para servicios de push conocidos
(evita que el servidor llame a direcciones arbitrarias). Sin claves VAPID ni token de Telegram las rutas
responden 404 y la interfaz no muestra las alertas. Probado en SQLite y en Postgres 16, con un servicio de
push y una Bot API simulados (`go run ./cmd/simulador`). Pasos para crear el bot: `README.md`, «Alertas».

**Base común de canales (20/12/2026):** el aviso se redacta una vez (`notify.Notice`) y cada canal lo
traduce con su plantilla (`PushPayload`, `TelegramHTML`). Los canales implementan `alerts.Channel` y el
`Dispatcher` reparte, reintenta una vez ante un 429 corto y registra cada envío. Un canal nuevo (correo,
WhatsApp) solo suma plantilla y canal. Pruebas en tres niveles: simuladores fieles a RFC 8030/8291/8292 y a
la Bot API; una prueba de punta a punta en Go (`internal/e2e`: API, base, motor, worker de Telegram y los
dos simuladores por HTTP) más un guion de navegador (`scripts/e2e/alertas.mjs`); y pruebas contra los
servicios reales (`TestLiveWebPush`, `TestLiveTelegram`) que se saltean hasta cargar las variables
`E2E_*` (placeholders en `.env.example`).

## 5. Login con Google y Facebook

**Flujo (en el servidor, sin SDKs en el navegador):**

1. El botón lleva a `GET /api/v1/auth/{google|facebook}/start`.
2. El backend genera `state` (anti-CSRF) y, para Google, `code_verifier` (PKCE). Los guarda en una cookie
   firmada de 10 minutos y redirige al proveedor.
3. El proveedor vuelve a `GET /api/v1/auth/{proveedor}/callback?code=…&state=…`.
4. El backend valida `state`, canjea el `code` por tokens y lee la identidad:
   - Google: valida el `id_token` (firma, `aud`, `iss`, vencimiento) y usa `sub`, `email` y `email_verified`.
   - Facebook: `GET /me?fields=id,name,email` con el token de acceso.
5. Busca `identities(proveedor, id)`. Si no existe y el correo coincide con una cuenta con correo
   **verificado**, vincula; si no, crea la cuenta. Inicia la sesión con la misma cookie de hoy.

**Lo que hay que crear (con tus cuentas):**

- Google Cloud: un proyecto, la pantalla de consentimiento (nombre, logo, dominio, URL de privacidad)
  y un cliente OAuth web con la URI de redirección `https://<dominio>/api/v1/auth/google/callback`.
- Meta for Developers: una app con el caso de uso «Facebook Login», la URL de privacidad, la URL de
  borrado de datos y la redirección `https://<dominio>/api/v1/auth/facebook/callback`; pasar la app a
  modo «Activo».
- Variables nuevas: `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `FACEBOOK_APP_ID`, `FACEBOOK_APP_SECRET`,
  `PUBLIC_BASE_URL`. Sin ellas los botones no aparecen.
- Páginas nuevas en la web: `/privacidad`, `/terminos` y `/borrar-datos`.

## 6. Experiencia «smooth» (referencia: CoinMarketCap)

Lo que observamos en su sitio y adoptamos:

- La barra de navegación se esconde al bajar y reaparece al subir (transición de 0,3 s).
- El encabezado de la tabla queda fijo al desplazarse.
- Aparece un botón flotante «Volver arriba».
- Los cambios de color al pasar el mouse duran entre 0,16 y 0,36 s.

Además: desplazamiento suave al tocar un menú, la sección actual marcada en la navegación, transición
al cambiar de pestaña y al abrir la ficha de un activo. Todo se apaga con `prefers-reduced-motion`.

## 7. Hoja de ruta

| Fase | Contenido | Depende de |
| --- | --- | --- |
| 1 · Hecho | Diseño «Claro mercado», favoritos, cuentas con correo, miedo y codicia | — |
| 2 · Hecho | Desplazamiento suave y animaciones; guaraní oficial (BCP) y casas de cambio | — |
| 3 · Código hecho | Migración a Postgres, sesiones en base, workers con lock, slog. Falta el deploy (Render Starter + base gestionada) | Decisiones 1 y 2 |
| 4 | Login con Google y Facebook; páginas legales; correo de verificación y recuperación | 3, decisiones 3, 4 y 5 |
| 5 · Hecho | Rutas del frontend y ficha `/moneda/{id}` con precio en ₲; historial escalonado con compactación y carga inicial de un año (CoinGecko gratis, Binance de respaldo); rangos 24 h, 7 d, 30 d, 90 d y 1 año | 3 |
| 6 · Hecho (sin canales reales) | Alertas de precio de cripto (sube, baja, cambia %) y del guaraní (BCP o casas), por Web Push y Telegram, con anti-spam. Falta configurar las claves VAPID y crear el bot. Correo y WhatsApp quedan fuera (pagos o con proveedor) | 3 |
| 7 · En curso | **Cartera hecha** (`/cartera`: compras y ventas, costo promedio, resultado en USD y en ₲ con el dólar del BCP de cada fecha, gráfico del valor con el historial propio). Faltan noticias y mapa de casas de cambio | 3, 5 |

## Fuentes

- Frankfurter: <https://api.frankfurter.dev/v2/providers>
- DolarPy: <https://github.com/melizeche/dolarpy> · Volpe: <https://github.com/aVolpe/cotizacion>
- CriptoYa: <https://criptoya.com/api>
- CoinGecko, planes: <https://www.coingecko.com/en/api/pricing> · `market_chart`:
  <https://docs.coingecko.com/demo/reference/coins-id-market-chart> · sin clave:
  <https://docs.coingecko.com/docs/keyless-public-api> · límites: <https://docs.coingecko.com/docs/common-errors-rate-limit>
- Binance, dominios de datos de mercado: <https://developers.binance.com/docs/binance-spot-api-docs/faqs/market_data_only>
- Render, precios de Postgres y discos: <https://render.com/pricing>
- Neon, pooler: <https://neon.com/docs/connect/connection-pooling> · Neon, precios: <https://neon.com/pricing>
- Render: <https://render.com/docs/free>, <https://render.com/docs/disks>,
  <https://render.com/changelog/free-postgresql-instances-now-expire-after-30-days-previously-90>
- Neon, plan gratuito: <https://neon.com/faqs/free-plan-limits-and-quotas> · Supabase, pausa:
  <https://supabase.com/docs/guides/platform/free-project-pausing>
- Google, verificación: <https://developers.google.com/identity/protocols/oauth2/production-readiness/sensitive-scope-verification>,
  <https://developers.google.com/identity/verification/authentication-verification>
- Facebook Login: <https://developers.facebook.com/docs/facebook-login/overview>,
  <https://developers.facebook.com/docs/development/create-an-app/app-dashboard/data-deletion-callback>
- Resend: <https://resend.com/pricing> · CryptoPanic: <https://cryptopanic.com/developers/api/about>
- WhatsApp: <https://developers.facebook.com/docs/whatsapp/pricing>
- Web Push: RFC 8291 <https://www.rfc-editor.org/rfc/rfc8291> · VAPID, RFC 8292 <https://www.rfc-editor.org/rfc/rfc8292> ·
  iOS: <https://webkit.org/blog/13878/web-push-for-web-apps-on-ios-and-ipados/>
- Telegram Bot API: <https://core.telegram.org/bots/api> · BotFather: <https://core.telegram.org/bots/features#botfather>
- Ley 7593/2025: <https://www.bacn.gov.py/leyes-paraguayas/12924/ley-n-7593-de-proteccion-de-datos-personales-en-la-republica-del-paraguay>
