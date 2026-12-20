# Guía de diseño · Hadouken «Claro mercado»

Esta guía es el estándar visual y de contenido del proyecto. Toda pantalla, componente o cambio de UI
la sigue. Si algo no está cubierto acá, se decide con el mismo criterio y **se agrega a esta guía en el
mismo PR**.

Referencia visual aprobada: **Fase diseño · Mercado claro** del canvas de propuestas
(<https://claude.ai/artifact/D8QpQsqdqKUXRuia6zWhsh>). Es la evolución de la dirección «Claro editorial»:
conserva la identidad (marca, Space Grotesk, titular con datos, acento cobalto, fondo crema) y suma la
estructura de los sitios de mercado (barra global, navegación blanca, widgets, pestañas y tabla densa).

---

## 1. Principios

1. **Denso pero ordenado.** La tabla de mercado puede ser densa (muchas columnas, filas de 64 px); todo lo
   demás respira. Barra global y navegación en blanco sobre fondo crema, una idea por widget.
2. **El dato cuenta la historia.** El titular de la pantalla es una frase construida con datos reales
   («Bitcoin sube 7,87 % hoy, pero sigue 22,6 % abajo en la semana»), no un rótulo genérico.
3. **Un solo acento.** El azul cobalto marca la acción principal y el dato que importa. Nada más compite
   con él: no hay degradados, sombras de color ni brillos.
4. **Honesto con los datos.** Nunca se muestran números inventados ni de relleno. Si falta un dato, se dice
   («Esperando la primera actualización») y se nombra la fuente de lo que sí se muestra.
5. **Primero el celular.** Todo se diseña a 375 px y se expande. Áreas táctiles de 44 px como mínimo.

## 2. Tokens

Los tokens viven en [`frontend/src/styles/_tokens.scss`](frontend/src/styles/_tokens.scss) como variables CSS.
**Prohibido escribir un color, tamaño de letra, radio o sombra literal en un componente:** siempre `var(--…)`.
Si hace falta un valor nuevo, se agrega como token y se documenta acá.

### Color

| Token | Valor | Uso |
| --- | --- | --- |
| `--color-bg` | `#F7F7F4` | Fondo de la app |
| `--color-surface` | `#FFFFFF` | Tarjetas, campos |
| `--color-surface-muted` | `#F2F2EC` | Campos de solo lectura, fondos secundarios |
| `--color-ink` | `#111418` | Texto principal, botón secundario relleno, tarjeta oscura |
| `--color-ink-muted` | `#5C6169` | Texto secundario, rótulos, fechas (contraste 5,9:1 sobre `bg`) |
| `--color-ink-inverse` | `#FFFFFF` | Texto sobre `ink` o `accent` |
| `--color-ink-inverse-muted` | `#C9CCD1` | Texto secundario sobre la tarjeta oscura |
| `--color-border` | `#E4E4DD` | Divisores y bordes de tarjeta |
| `--color-border-strong` | `#D9D9D2` | Bordes de campos y botones secundarios |
| `--color-accent` | `#2F5BFF` | Acción principal, enlaces, dato destacado, foco |
| `--color-accent-soft` | `#E8EDFF` | Fondo de selección del acento |
| `--color-up` / `--color-up-soft` | `#0B6B4C` / `#E3F4EC` | Variación positiva (texto / fondo de chip) |
| `--color-down` / `--color-down-soft` | `#C2203A` / `#FCE8EA` | Variación negativa y errores (≥ 5:1 sobre `bg` y `surface`) |
| `--color-up-vivid` / `--color-down-vivid` | `#16C784` / `#EA3943` | **Solo marcas gráficas** (sparklines, gráfico). Nunca texto: no llegan a 4,5:1 |
| `--color-accent-muted` | `#9DB0FF` | Segundo tramo de barras de participación (ETH en dominancia) |
| `--color-star` | `#F5B800` | Estrella de favorito marcada |
| `--gauge-1` … `--gauge-5` | `#EA3943` → `#16C784` | Tramos del medidor de miedo y codicia |
| `--color-warn` / `--color-warn-soft` | `#7A5200` / `#FBF1DC` | Avisos no bloqueantes |

Reglas:

- Subas y bajas **nunca se distinguen solo por color**: en tablas y listas llevan triángulo (`.trend`: ▲ / ▼
  más un texto oculto «sube» / «baja» para lectores de pantalla); en chips, signo (`+` / `−`) y fondo suave.
- La barra global y la navegación van sobre `surface` (blanco); el resto de la página sobre `bg` (crema).
- El acento no se usa para variaciones de precio (eso es `up`/`down`).
- Todo texto cumple 4,5:1 de contraste; los rótulos chicos grises usan `--color-ink-muted`, nunca más claro.

### Tipografía

| Rol | Familia | Tamaño / peso | Token |
| --- | --- | --- | --- |
| Titular de pantalla (`h1`) | Space Grotesk | `clamp(36px, 5.2vw, 64px)` / 600, interlineado 1,04, tracking −0,035em | `--text-display` |
| Titular compacto del inicio | Space Grotesk | `clamp(28px, 3.4vw, 40px)` / 600, interlineado 1,1 | `--text-headline` |
| Título de sección (`h2`) | Space Grotesk | 26 px / 600, tracking −0,02em | `--text-h2` |
| Título de tarjeta (`h3`) | Space Grotesk | 20 px / 600 | `--text-h3` |
| Marca «hadouken.» | Space Grotesk | 22 px / 700, punto en `accent` | `--text-wordmark` |
| Cifra grande (KPI) | Space Grotesk | 30 px / 600 | `--text-figure` |
| Navegación y filas de lista | Inter | 15 px / 500 | `--text-nav` |
| Cuerpo | Inter | 16 px / 400–500, interlineado 1,5 | `--text-body` |
| Secundario | Inter | 14 px | `--text-small` |
| Rótulo / pie | Inter | 13 px | `--text-caption` |

- Las fuentes se sirven desde la propia app (`@fontsource-variable/inter`, `@fontsource-variable/space-grotesk`).
  **No** se cargan desde Google Fonts: la política de seguridad (CSP) del backend lo bloquea.
- Todo número que se compara (precios, porcentajes, tablas) usa la clase `.num` (cifras tabulares).
- Mayúsculas sostenidas: no. Los rótulos van en tipo oración.

### Espacio, radios y movimiento

- Escala de espacio (múltiplos de 4): `--space-1` 4 px · `--space-2` 8 · `--space-3` 12 · `--space-4` 16 ·
  `--space-5` 20 · `--space-6` 24 · `--space-8` 32 · `--space-10` 40 · `--space-14` 56 · `--space-18` 72.
- Ancho máximo de contenido: `--content-max` 1280 px, con 32 px de margen lateral (20 px en celular).
- Radios: `--radius-sm` 10 px (pestañas, buscador) · `--radius-md` 14 px (campos) · `--radius-lg` 16 px
  (tarjetas y tabla) · `--radius-pill` 999 px (botones, píldoras y chips).
- Alturas: `--tab-h` 36 px (pestañas y píldoras) · `--row-h` 64 px (filas de la tabla de mercado).
- Sin sombras: la profundidad se marca con borde `--color-border` o con la tarjeta oscura.
- Sin sombras de profundidad. La única excepción es el anillo temporal de 3 px en `--color-accent-soft` que
  marca la sección de destino tras navegar (`.is-target`, 1,2 s), con el mismo criterio que el anillo de foco.

### Movimiento

- Microinteracciones (color, fondo, borde): `--ease` (150 ms).
- Desplazamientos y apariciones: `--dur-fast` 160 ms o `--dur-base` 300 ms con la curva `--ease-out`.
  Solo se animan `transform` y `opacity` (nunca `top`, `height` ni `width`, salvo el `top` del encabezado fijo).
- Todo movimiento queda detrás de `prefers-reduced-motion: no-preference`; con movimiento reducido los
  saltos son instantáneos y no hay animaciones de entrada.

## 3. Componentes

Las clases base viven en [`frontend/src/styles.scss`](frontend/src/styles.scss) y se reutilizan; un componente
nuevo no redefine botones, campos ni tarjetas. `app.scss` (cabecera, inicio y piezas compartidas como la
tabla, `.coin` y `.chart`) va sin encapsular para que lo usen todas las páginas; una página nueva suma solo
sus estilos propios en su `.scss` (como `pages/asset/asset.scss`).

| Clase | Qué es | Notas |
| --- | --- | --- |
| `.btn` + `.btn-primary` | Botón principal | Píldora 46 px, fondo `accent`, texto blanco. Uno por vista. |
| `.btn` + `.btn-dark` | Botón fuerte secundario | Fondo `ink`; filtros activos. |
| `.btn` + `.btn-ghost` | Botón secundario | Borde `border-strong`, fondo transparente. |
| `.icon-btn` | Botón de solo icono | 44 × 44 px, siempre con `aria-label`. |
| `.card` | Tarjeta | Fondo blanco, borde, `radius-lg`, padding 24 px. |
| `.card-ink` | Tarjeta oscura | Fondo `ink`; máximo una por vista, para estado o acción destacada. |
| `.field` | Campo con rótulo | `<label>` arriba (13 px, `ink-muted`) y control de 52 px, `radius-md`. |
| `.chip-up` / `.chip-down` / `.chip-flat` | Variación | Píldora con fondo suave y texto de 14 px / 600. |
| `.chip-sm` | Variación compacta | Se suma a `.chip-*` junto a una cifra en listas y tarjetas (13 px). Sobre la tarjeta oscura, la variación va siempre en chip (el texto `up`/`down` no llega al contraste sobre `ink`). |
| `.tag` (+ `.tag-warn`, `.tag-neutral`) | Etiqueta de estado | Píldora de 13 px: `accent` sobre `accent-soft` para «Mejor» (precio destacado de una pizarra); `warn` para «Dato viejo»; `neutral` (`ink-muted` sobre `surface-muted`) para datos de contexto como el puesto en el ranking («#1»). No es una variación: sin signo ni triángulo. |
| `.notice` (+ `-warn` / `-error`) | Aviso | Bloque con fondo suave, sin iconos de alarma. |
| `.eyebrow` | Línea de contexto | 14 px `ink-muted` sobre un titular (fecha, actualización). |
| `.num` | Cifras | Tabulares. |
| `.tabs` + `.tab` (`.is-active`) | Pestañas | Filtros de la tabla (Top, Favoritos, Subas…). `role="tab"` y `aria-selected`. |
| `.pill` | Atajo | Píldora blanca con icono en `accent`; lleva a una sección o acción. |
| `.trend` (+ `-up` / `-down` / `-flat`) | Variación con triángulo | Usar el componente `<app-trend [value]>` (`ui/trend.ts`): incluye el texto oculto. |
| `.coin` (+ `.coin-lg`) | Logo del activo | Componente `<app-coin [image] [symbol]>` (`ui/coin.ts`): 28 px, 40 px en la ficha; sin imagen, la inicial sobre `surface-muted`. |
| `.switch` | Interruptor activa/pausada | `role="switch"` con `aria-checked` y `aria-label`; pista de 40 × 24 px (`--space-10` × `--space-6`) en `border-strong` o `accent` con el texto «Activa»/«Pausada» al lado; 44 px de alto táctil. Solo en `pages/alerts`. |
| `.seg` (`.seg-3`, `.seg-5`) | Pestañas segmentadas | Opciones excluyentes dentro de un formulario (2, 3 o 5 columnas iguales con borde). En `ui/alert-form`; la cartera usa el mismo patrón (`.pf-side-tabs`). |
| `.star-btn` (`.is-on`) | Favorito | Botón de 44 px con `aria-pressed` y `aria-label` «Agregar/Quitar … de favoritos». |

### Iconos

- SVG en línea, trazo de 1,75 px, `stroke="currentColor"`, sin relleno, 20 px en botones y 22 px en la
  navegación inferior. Los decorativos llevan `aria-hidden="true"`.
- **Nunca emojis** como iconos ni en la interfaz.

### Gráficos

- Línea de 2,5 px sin relleno de área, color `up` o `down` según la tendencia del período mostrado.
- Grilla horizontal de 1 px en `--color-border`; sin ejes verticales ni sombras.
- Debajo del gráfico: rango del período y **fuente**. Mini-gráficos (sparklines) de 32 px de alto.
- Línea de referencia (solo la cartera, «lo que pagaste»): 1,5 px punteada (`6 5`) en `--color-ink-muted`,
  con la misma escala que la línea principal y una leyenda debajo (`.legend-line`). Nunca más de dos líneas.

## 4. Patrones de pantalla

- **Inicio «Mercado»:** barra global blanca (criptos, capitalización, volumen, dominancia, miedo y codicia,
  fuente y hora) → navegación blanca (marca, secciones, buscador con atajo `/`, actualizar, cuenta) →
  titular compacto con dato y píldoras de atajo → cuatro widgets (estado del mercado, se mueven hoy,
  divisas en `card-ink`, conversor) → pestañas + tabla densa → estado del sistema (solo administración).
  Con menos de 1100 px los widgets pasan a dos columnas; en celular a una, y aparece la navegación
  inferior fija.
- **Tabla de mercado:** estrella, #, nombre (icono + nombre + símbolo, enlace a la ficha `/moneda/{id}`),
  precio, 1 h, 24 h, 7 d (`.trend`), capitalización, volumen y sparkline de 7 días. En celular quedan
  estrella, nombre y precio con la variación de 24 h debajo; nada desborda los 375 px (los textos ocultos
  viven dentro de un contenedor `position: relative`).
- **Ficha de una moneda** (`/moneda/{id}`, tablero «Detalle» del canvas): migas «Mercado › Nombre» →
  logo `.coin-lg`, nombre (`h1` en `--text-headline`), símbolo, `.tag-neutral` con el puesto y el botón
  `.btn-ghost` de favorito («Agregar a favoritos» / «En favoritos», `aria-pressed`) → precio en
  `--text-display` con la variación de 24 h (`.trend`) y su equivalente en guaraníes con el dólar del BCP →
  tarjeta del gráfico con pestañas 24 h, 7 d, 30 d, 90 d y 1 año (historial propio, completado con
  CoinGecko o Binance; si todavía no hay, la tendencia de 7 días del proveedor, y se aclara), rango de fechas
  (desde 30 d, solo el día: `12 dic 2025`, `formatChartDay`), aviso `.caption` con `role="status"` mientras
  se carga el último año, fuente con la resolución del período, mínimo, máximo y variación del período en chip →
  cifras (capitalización, volumen, ranking). Al costado (360 px; debajo con menos de 1100 px): rango de
  24 h (barra con `--color-up-vivid` y marca del precio), conversor moneda → USD → PYG y variaciones de
  1 h, 24 h y 7 d, y (si el servidor tiene alertas) la tarjeta «Alertas de {símbolo}»: lista corta de las
  alertas de esa moneda, el formulario «Nueva alerta» con el activo fijo y el enlace a `/alertas`. No se
  muestran datos que no guardamos (oferta circulante, máximo histórico). Si la moneda no existe: «No encontramos esa moneda» con
  el botón «Ver el mercado».
- **Cartera** (`/cartera`, tablero «Cartera» del canvas): `eyebrow` → «Mi cartera» (`h1` en
  `--text-headline`) → valor total en `--text-display` → cambio del día (`.trend` y monto con signo) →
  resultado de lo que se tiene (monto en `text-up`/`text-down` más `.chip-sm`) y lo realizado en ventas. A la
  derecha, pestañas USD / ₲ PYG (la elección se recuerda en el navegador; ₲ queda deshabilitado sin tasa del
  BCP) y «Agregar operación» (`.btn-ghost`, baja al formulario). Columna principal: tarjeta del gráfico
  (valor contra lo pagado, 7 d, 30 d, 90 d, 1 año y Todo) → «Tenencias» en `.market-table` (activo con su
  participación, precio con `.trend`, tenencia con cantidad, costo promedio, resultado y botón «Registrar
  una venta») → «Operaciones» (`.tag` «Compra» o `.tag-neutral` «Venta», fecha, cantidad y precio, total y
  borrar con confirmación en línea, sin diálogos). Al costado (360 px): «Distribución» con una barra por
  activo en `--color-accent` sobre `surface-muted` (sin colores por marca) y el formulario (Compra/Venta en
  pestañas, buscador de activo con sugerencias, moneda del precio (Dólares/Guaraníes en pestañas;
  al cambiar, lo escrito se convierte con el dólar del BCP de hoy), cantidad, precio por unidad con «Usar el
  precio actual», fecha y hora, nota, total en USD y ₲, un único `.btn-primary`). En celular la tabla deja activo,
  tenencia y resultado. Los números que escribe la persona aceptan `0,5`, `1.445,17` y `0.5`
  (`parseDecimal`). Vacío: «Todavía no cargaste operaciones» con el formulario a mano.
- **Alertas** (`/alertas`, tablero «Seguimiento» del canvas; solo si el servidor tiene Web Push o
  Telegram): `eyebrow` → «Alertas» (`h1` en `--text-headline`) → frase de qué hace. Columna principal:
  pestañas «Mis alertas · n» / «Historial de avisos» → lista en `.card` (logo o `₲` en `.coin`, título «Bitcoin
  sube de $100.000,00», detalle «Hoy … · faltan 4,9 %» o «ya avisó» con el valor de rearme y el último
  aviso, `.tag-neutral` por canal, `.tag-warn` «Pausada», interruptor y borrar con confirmación en línea).
  El historial muestra título, texto, hora y canal con «Enviado» (`.tag-neutral`) o «Falló» (`.tag-warn`
  y el motivo en `--color-down`). Al costado (360 px): «Nueva alerta» y «Canales» (`#canales`):
  notificaciones de este navegador (activar o desactivar, aviso si están bloqueadas o no se admiten) y
  Telegram (vincular con un enlace de un solo uso que se abre en otra pestaña; la página se actualiza
  sola), «Mandarme un aviso de prueba» y la explicación del anti-spam. En celular las etiquetas y los
  controles pasan debajo del texto de cada alerta.
- **Formulario «Nueva alerta»** (`ui/alert-form`, se usa en `/alertas` y en la ficha): pestañas
  segmentadas (`.seg`) Cripto / Divisa en guaraníes → buscador de activo con sugerencias, o moneda (USD,
  BRL, ARS, EUR, USDT) y fuente (Oficial BCP / Venta casas / Compra casas; BCP deshabilitado para USDT) →
  «Avisame cuando» Sube de / Baja de / Cambia % → valor con unidad (`$`, `₲` o `%`), el dato de hoy con su
  fuente y «Sugerir 5 % …» → casillas de canal (deshabilitadas y desmarcadas si el canal no está activo,
  con enlace a «Canales») → vista previa «Así te llega» (`surface-muted`, el mismo texto que manda el
  servidor) → un único `.btn-primary` «Crear alerta».
- **Rutas y navegación entre páginas:** los enlaces de la cabecera y la navegación inferior apuntan a
  `/#seccion` (salvo «Cartera» y «Alertas», que son rutas propias y quedan marcadas mientras se está en
  ellas; «Alertas» solo aparece si el servidor tiene algún canal, y la navegación inferior pasa de cinco a
  seis destinos); desde otra página vuelven al inicio y bajan a la sección. Escribir en el buscador desde
  la ficha lleva a la tabla. Al volver atrás desde una ficha, el inicio queda donde estaba. Cada página
  tiene su título en la pestaña del navegador («Bitcoin (BTC) · Hadouken»).
- **Navegación y scroll** (como los sitios de mercado): los enlaces del menú llevan a su sección con
  scroll suave, dejan la sección marcada (`.is-current`, subrayado en `accent`) y actualizan la URL (`#cripto`)
  sin recargar. La cabecera (barra global + navegación) es fija: se esconde al bajar y vuelve al subir.
  Con 1200 px o más el encabezado de la tabla queda fijo debajo de ella. Pasados 700 px aparece el botón
  «Volver arriba». Al cambiar de pestaña la tabla baja su opacidad mientras carga, en vez de vaciarse.
- **Sección «Guaraní»** (ancla `#divisas`, en la navegación superior e inferior): pestañas de moneda
  (USD, BRL, ARS, EUR, USDT) → tres tarjetas (oficial BCP con variación diaria, mejor compra, mejor venta,
  con cifra `--text-figure`) → pizarra de casas ordenable (casa, compra, venta, hora, fuente; encabezados
  como botones con `aria-sort`) junto al gráfico histórico del BCP (30 d, 90 d, 1 año). El mejor precio va
  en `accent` con `.tag` «Mejor»; los datos con más de 3 h llevan `.tag-warn` «Dato viejo» y van al final.
  Debajo, las referencias (BCP y DNIT), la explicación «Compra: lo que la casa te paga. Venta: lo que te
  cobra.» y las fuentes con su hora. En celular la hora y la fuente pasan debajo del nombre.
- **Widget «Guaraní hoy»** (`card-ink`): USD, BRL, ARS, EUR y UYU en guaraníes según el BCP, con la variación
  contra el día hábil anterior en `.chip-sm`. El conversor ofrece PYG con la tasa del BCP y nombra la fuente
  de las monedas elegidas.
- **Subas y bajas** se calculan dentro del top 100 por capitalización, para no mostrar activos sin liquidez.
- **Estados:** vacío = frase que explica qué falta y qué va a pasar; carga = el mismo layout con
  «Actualizando…»; error = `.notice-error` con el motivo en lenguaje llano.

## 5. Contenido y formato

- Español del Paraguay con voseo («Ingresá», «Buscá»). Frases cortas, sin signos de exclamación.
- Números con formato `es-PY`: punto de miles y coma decimal (`$46.980,00`, `+7,87 %`). Entre el número y su unidad
  (`%`, `M`, `mil M`, `billones`, `d`, `h`) va un **espacio duro** (`NBSP` de `format.ts` o `&nbsp;`) para que no se corten.
- Todo formato sale de [`frontend/src/app/format.ts`](frontend/src/app/format.ts); no se usa `Intl` ni `toFixed` suelto en componentes.
- Guaraníes con `formatGuarani` (`format.ts`): `₲ 6.312`, sin decimales y con espacio duro. Solo una tasa por
  unidad menor a ₲ 100 (peso argentino, yen) lleva dos decimales para no perder el dato: `₲ 5,23`. Los montos
  convertidos a PYG van sin decimales.
- Montos grandes: `M` = millones, `mil M` = miles de millones, `billones` = 10¹². Nunca `B` (en español
  «billón» es 10¹² y genera confusión).
- Fechas: «Domingo 6 de diciembre» y horas de 24 h (`23:23`).
- Siempre se nombra la fuente del dato (CoinGecko, Binance, Frankfurter/BCE, BCP vía Frankfurter, DolarPy,
  Cotizaciones Volpe, CriptoYa, alternative.me), y en las pizarras también la hora de cada dato.
- Pie fijo: «Datos informativos, no asesoramiento financiero».

## 6. Accesibilidad

- HTML semántico: `<button>`, `<a href>`, `<label>` + `<input>`; nunca `click` en un `<div>`.
- Foco visible: anillo de 2 px en `--color-accent` con 2 px de separación (`:focus-visible`).
- Un único `<h1>` por vista; la jerarquía de encabezados no salta niveles.
- Áreas táctiles de 44 px como mínimo; textos de 13 px como mínimo.

## 7. Checklist para cada PR de UI

- [ ] Solo usa tokens (`var(--…)`): ningún color, radio, sombra o tamaño de letra literal.
- [ ] Reutiliza las clases base (`.btn`, `.card`, `.field`, `.chip-*`, `.notice`) en vez de crear variantes.
- [ ] Funciona a 375 px y a 1440 px; nada se corta ni desborda.
- [ ] Números con `.num` y formato `es-PY`; variaciones con triángulo (`.trend`) o con signo y chip.
- [ ] Ningún emoji, degradado ni sombra; iconos SVG de trazo.
- [ ] Muestra la fuente de los datos y estados vacíos/errores redactados.
- [ ] Contraste ≥ 4,5:1 y foco visible en todo control.
- [ ] Si se agregó un token o patrón, esta guía se actualizó en el mismo PR.
