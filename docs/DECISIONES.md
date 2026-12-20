# Registro de decisiones · Hadouken

Decisiones de producto, infraestructura y forma de trabajo que no se deducen del código. Una entrada por
decisión, la más nueva arriba. Si una decisión cambia, no se borra: se agrega una entrada nueva que la
reemplaza y se marca la anterior como «Reemplazada».

El detalle técnico y de costos está en [`PLAN.md`](PLAN.md); el estándar visual, en
[`../DESIGN.md`](../DESIGN.md).

| Fecha | Decisión | Motivo | Estado |
| --- | --- | --- | --- |
| 20/12/2026 | **Avisos sobre una base común y pruebas en tres niveles.** El aviso se redacta una vez y cada canal (Web Push, Telegram) lo traduce con su plantilla y su emisor detrás de una interfaz común. Se prueba con simuladores que siguen la documentación oficial, una prueba de punta a punta y pruebas contra los servicios reales que esperan variables `E2E_*` vacías hasta tener claves. | Pedido de Alfred: hacer un canal primero y después el otro, definir bases para armar los mensajes y dejar lugar para las claves del E2E real. Sumar correo o WhatsApp después no toca el motor. | Vigente |
| 20/12/2026 | **Alertas solo por canales gratis: Web Push y Telegram.** Sin correo (Resend) ni WhatsApp por ahora. Las claves VAPID y el token del bot van como variables de entorno; sin ellas la función queda oculta. El bot lo crea el dueño del proyecto con @BotFather. Anti-spam: rearme con margen de 0,5 %, 30 min entre avisos de una alerta y 20 alertas por hora por cuenta. | Sigue la decisión de no pagar proveedores: Web Push no usa proveedor y la Bot API de Telegram es gratis. Crear el bot es una cuenta de terceros. | Vigente |
| 20/12/2026 | **Cartera: precios en dólares o en guaraníes.** Cada operación se carga en USD o en ₲ y se pasa a la otra moneda con el dólar del BCP del día en que se hizo. El resto del cálculo (costo promedio, no vender más de lo que se tenía) sigue igual. | Pedido de Alfred: mucha gente compra USDT o cripto pagando en guaraníes, por ejemplo en casas de cambio. | Vigente |
| 20/12/2026 | **Cartera: costo promedio y guaraníes con el dólar del día.** El resultado se calcula con el costo promedio ponderado; las operaciones se cargan con precio en dólares por unidad y, en guaraníes, cada compra se valúa con el dólar del BCP del día en que se hizo. No se permite vender más de lo que se tenía en esa fecha. | Es el método más común y fácil de explicar; valuar en ₲ con el dólar de cada fecha muestra lo que realmente ganó o perdió alguien que piensa en guaraníes. Cargar precios en ₲ queda para más adelante. | Reemplazada (precios en ₲, 20/12/2026) |
| 20/12/2026 | **Producción final en AWS.** No nos quedamos en Render: la migración a AWS se hace al final, cuando el resto de las fases esté listo. Hasta entonces Render sigue como entorno actual. | Decisión del equipo sobre el destino de producción; se deja para el final para no frenar las fases en curso. | Vigente |
| 19/12/2026 | **Historial largo solo con fuentes gratis.** La carga del último año usa la API pública sin clave de CoinGecko y, de respaldo, las velas públicas de Binance. La clave Demo de CoinGecko (gratis, pero pide abrir una cuenta) queda opcional y sin usar hasta que se decida. | Sigue la decisión de no pagar proveedores; el plan Demo y el pago limitan igual el histórico a un año en el primer caso. Ver `PLAN.md` § 4, «Historial largo». | Vigente |
| 19/12/2026 | **Nombre de la marca: en revisión.** «Hadouken» se mantiene como nombre de trabajo hasta elegir uno nuevo. «Mboypa» queda anotado como finalista; «Ondaken» fue descartado. Se sigue buscando (cuatro tandas al 20/12/2026): puede ser en cualquier idioma, memorable, y no debe traer problemas de uso. | «Hadouken» es el nombre de un golpe de Street Fighter (Capcom) y usarlo en público puede traer problemas de marca; además `hadouken.com` no está disponible. | Pendiente de elección |
| 19/12/2026 | **Sin suscripciones pagas a proveedores de terceros** (plan de CoinGecko, Neon Launch y similares). Se buscan soluciones con planes gratuitos. | Control de costos mientras el proyecto no está publicado. | Vigente |
| 19/12/2026 | **Postgres: código listo, sin deploy.** El soporte de Postgres (fase 3) está en `ken`, pero no se contrata base gestionada ni se cambia `render.yaml` por ahora. | El plan gratuito de Neon no alcanza con sincronización cada 60 s y la alternativa (Render Postgres) tiene costo mensual; se decidió esperar. Ver `PLAN.md` § 2. | Vigente |
| 19/12/2026 | **Se trabaja solo en `ken`, sin PR a `riu`.** Abrir el PR o fusionar se decide más adelante. | Producción despliega `riu`; se prefiere acumular las fases en `ken` antes de proponer la fusión. | Vigente |
| 19/12/2026 | **El trabajo se sube al fork `alfrecanodiaz/HADOUKEN`.** Más adelante hay que unirlo con el repositorio original (`Josboga92/HADOUKEN`). | Desde el entorno de trabajo en la nube el push al repositorio original era rechazado (403). | Vigente |

## Cómo sumar una decisión

- Una fila nueva arriba de la tabla, con fecha `dd/mm/aaaa`, la decisión en una frase, el motivo y el estado
  (`Vigente`, `Pendiente de elección` o `Reemplazada`).
- Nada de contraseñas, claves ni hallazgos de seguridad: el repositorio es público.
