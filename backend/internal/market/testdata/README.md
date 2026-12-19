# Fixtures de proveedores del guaraní

Respuestas para las pruebas de los parsers (los tests no usan red).

- `live_*_2026-12-19.json`: respuestas reales guardadas tal cual el 19/12/2026 (sábado).
- El resto se armó con la forma que documenta cada proveedor y valores controlados,
  para probar casos borde (ceros, cifras en texto, fechas en milisegundos).

| Archivo | Fuente | Forma |
| --- | --- | --- |
| `bcp_latest.json` | Frankfurter v2 `/v2/rates?base=PYG&providers=BCP` | `lib/public/v2/openapi.json` (esquema `Rate`) |
| `dolarpy.json` | DolarPy `/api/1.0/` | `create_json()` en `coti.py` de melizeche/dolarpy |
| `volpe_usd.json` | Volpe `/api/exchange/USD` | `ExchangeController.ResultData` de aVolpe/cotizacion |
| `criptoya_usdt.json` | CriptoYa `/api/usdt/pyg/0.1` | documentación de criptoya.com/api |
