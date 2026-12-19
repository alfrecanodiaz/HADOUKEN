# Agente Hadoken

Dashboard web de cotizaciones y métricas de mercado, con Angular en el frontend,
Go en el backend y SQLite para eventos y series locales.

## Diseño

La interfaz sigue la guía [`DESIGN.md`](DESIGN.md) (dirección «Claro mercado», evolución de «Claro editorial»): tokens, tipografía,
componentes base, formato de números y checklist para cada PR de UI. Es obligatoria para todo cambio visual.

## Stack

- **Backend:** Go 1.24+, servidor HTTP REST, autenticación por cookie (bcrypt), almacenamiento SQLite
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
- Los gráficos muestran el historial local acumulado y la tendencia del proveedor.
- El índice de miedo y codicia se consulta cada hora en alternative.me (gratuito, con atribución visible).
  La dominancia de BTC y ETH se calcula con las capitalizaciones guardadas.
- **Cuentas propias y favoritos:** con `ALLOW_SIGNUP=true` cualquiera puede crear una cuenta con correo y
  contraseña (bcrypt, 10 a 72 caracteres) y marcar favoritos. La cuenta del `.env` (`APP_USER`) sigue
  funcionando y es la única que ve el registro de eventos. Todavía no hay verificación de correo ni
  recuperación de contraseña (requieren un proveedor de correo).
- En Render (plan free) la base SQLite se borra en cada deploy: por eso `render.yaml` deja
  `ALLOW_SIGNUP=false` hasta contar con disco persistente o una base gestionada.
- Los datos son informativos: no son asesoramiento financiero.

## API

| Ruta | Acceso | Qué hace |
| --- | --- | --- |
| `GET /healthz` | público | salud |
| `POST /api/v1/login`, `GET /api/v1/session`, `POST /api/v1/logout` | público | sesión |
| `GET /api/v1/config`, `POST /api/v1/register` | público | registro (si `ALLOW_SIGNUP=true`) |
| `GET /api/v1/favorites`, `PUT/DELETE /api/v1/favorites/{id}` | sesión | favoritos |
| `GET /api/v1/dashboard` | sesión | resumen, FX del BCE, estado de sincronización |
| `GET /api/v1/assets?page&page_size&search&sort&favorites=1` | sesión | tabla cripto |
| `GET /api/v1/assets/{id}/history?hours` | sesión | serie local |
| `GET /api/v1/fx?provider=BCP` | sesión | última tasa por moneda (₲ por unidad) y la del día anterior |
| `GET /api/v1/fx/{moneda}/history?days=90` | sesión | serie diaria del BCP (7 a 3650 días) |
| `GET /api/v1/exchanges?currency=USD` | sesión | pizarra de casas (USD, BRL, ARS, EUR, USDT): compra, venta, hora, fuente, `stale`, mejor compra y mejor venta, referencias BCP y DNIT |
| `GET /api/v1/events` | solo admin | registro del sistema |

## Requisitos

- Go 1.24 o superior
- Node.js 24.15+ (o 22.22.3+) y npm — lo exige Angular CLI 22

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
perderse al suspender, reiniciar o volver a desplegar. Para conservarlo, usá
un plan pago con disco persistente montado en `/app/data`.

## Registro

SQLite conserva eventos de autenticación, sincronización, cotizaciones y pares FX.
Las API keys, contraseñas y cookies nunca se registran.
