# Fixtures de proveedores del guaraní

Respuestas de ejemplo para las pruebas de los parsers (los tests no usan red).
Se armaron con la forma que documenta cada proveedor y valores cercanos a los
verificados el 7/12/2026; cuando haya acceso en vivo conviene reemplazarlas por
respuestas reales guardadas tal cual.

| Archivo | Fuente | Forma |
| --- | --- | --- |
| `bcp_latest.json` | Frankfurter v2 `/v2/rates?base=PYG&providers=BCP` | `lib/public/v2/openapi.json` (esquema `Rate`) |
| `dolarpy.json` | DolarPy `/api/1.0/` | `create_json()` en `coti.py` de melizeche/dolarpy |
| `volpe_usd.json` | Volpe `/api/exchange/USD` | `ExchangeController.ResultData` de aVolpe/cotizacion |
| `criptoya_usdt.json` | CriptoYa `/api/usdt/pyg/0.1` | documentación de criptoya.com/api |
