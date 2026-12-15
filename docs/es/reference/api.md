# APIs REST y Redis

## Endpoints públicos del WAF

Servidos automáticamente en sitios web protegidos:

| Método | Ruta | Descripción |
| :--- | :--- | :--- |
| `GET` | `/.waf/v1/session` | Devuelve `site`, `protected`, `verify_level` (`0`–`3`), `verify_mode`, `clearance_ttl`, `cleared` y (cuando está autorizado) `expires_at` / `expires_in` |
| `DELETE` | `/.waf/v1/session` | Limpia la cookie de autorización del visitante (`204 No Content`) |
| `POST` | `/.waf/v1/challenges` | Emite un desafío PoW SHA-256 de un solo uso (`201 Created`) |
| `POST` | `/.waf/v1/verifications` | Verifica una solución PoW, fija la cookie firmada y devuelve `{"ok": true, "expires_in": <ttl>}` (admite el alias `/.waf/verify`) |
| `GET` | `/.waf/assets/{name}` | Sirve recursos PNG incrustados de desafío (alias `/.waf/v1/assets/{name}`, con caché `ETag`) |

## Endpoints del portal de verificación (SSH y Minecraft)

Servidos en `verify_port` (por defecto `8443`), o en `https_port` (`443`) cuando `verify_port` coincide con `https_port` y hay sitios HTTP activos:

| Método | Ruta | Descripción |
| :--- | :--- | :--- |
| `GET` | `/v/{token}` | Sirve la página PoW en el navegador para un ticket de puerta SSH o Minecraft (tokens de 8 caracteres insensibles a mayúsculas/minúsculas; admite el alias `/verify/{token}`) |
| `POST` | `/.waf/gate/verify` | Verifica `{token, challenge_id, nonce, verified}` y guarda una autorización IP (`{"ok": true, "service": ..., "client_ip": ..., "expires_in": <ttl>}`) |
| `GET` | `/.waf/assets/{name}` | PNGs de la mascota incrustados (admite el alias `/.waf/v1/assets/{name}`) |
| `GET` | `/.well-known/acme-challenge/{token}` | Respuesta de desafío ACME HTTP-01 para el dominio del portal o certificados IP RFC 8738 |

## Admin REST API local

Se habilita con `admin 127.0.0.1:2019`, `--admin 127.0.0.1:2019` o `GYMBAG_ADMIN=127.0.0.1:2019`.

Cada solicitud necesita una cabecera `Authorization: Bearer <token>`; sin ella, o con un token incorrecto, la respuesta es `401 Unauthorized`. El token es `admin_token` (Gymbagfile/JSON) o `GYMBAG_ADMIN_TOKEN` si están definidos (al menos 16 caracteres); si no, es un token aleatorio que Gymbag genera en el primer arranque en `<cert_dir>/admin_token` (modo `0600`; `/var/lib/gymbag/certs/admin_token` para el servicio empaquetado). Mientras `admin_token` o `GYMBAG_ADMIN_TOKEN` estén definidos, Gymbag no escribe ni lee ese archivo, y un archivo anterior queda inactivo; bórralo, o volverá a ser válido si quitas el ajuste. Cuando Gymbag sí usa el archivo y otros usuarios pueden leerlo, Gymbag lo restringe a `0600` o se niega a arrancar. `gymbag console` encuentra el token por sí solo cuando se ejecuta con la configuración, el entorno y el directorio de trabajo del servidor (un `cert_dir` relativo se resuelve desde él). Si no, pásale el token: `GYMBAG_ADMIN_TOKEN=... gymbag console` para un token configurado o `--token-file` para uno generado; para el servicio empaquetado, cuyo archivo de token solo pueden leer root y el servicio, eso es `sudo gymbag console --token-file /var/lib/gymbag/certs/admin_token`. `PUT /api/v1/config` solo cambia el servidor en ejecución, no su archivo de configuración ni su entorno: tras un `PUT` que cambia `admin_token` o `cert_dir`, la consola sigue encontrando el token anterior y recibe `401`, así que pásale el nuevo.

```bash
TOKEN=$(sudo cat /var/lib/gymbag/certs/admin_token)   # o bien: cat ./certs/admin_token
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/health
```

::: warning Mantén la Admin API en loopback
La Admin API puede reemplazar toda la configuración, incluidas las raíces de archivos estáticos, los upstreams y las reglas, y manejar la consola de Minecraft. Mantenla en `127.0.0.1:2019` y guarda el archivo de token en privado: la API se sirve por HTTP sin cifrar, así que cualquiera en la ruta de red hacia una dirección `admin` que no sea loopback puede leer el token. Además, las solicitudes se rechazan con `403 Forbidden` si su `Host` es un nombre distinto de `localhost` o del host de `admin` (contra el DNS rebinding) o si su `Origin` no coincide con `Host` (contra el CSRF desde el navegador). Estas comprobaciones no sustituyen al token: un `Host` con una dirección IP las supera.
:::

| Método | Ruta | Descripción |
| :--- | :--- | :--- |
| `GET` | `/api/v1/health` | Estado, `sites_count`, `ssh_enabled`, `minecraft_enabled`, `tls_source`, `threat_entries`, `ai_entries`, `vpn_entries`, conteo de `remote_rules` cargadas y estado de `minecraft_server` (`running`, `pid`, `java_major`, `required_java`, `mc_version`, `restarts`, `eula_blocked`, `last_error`) cuando `server_jar` está configurado |
| `GET` | `/api/v1/tls` | Origen TLS activo, ruta de certificado, proveedor SSL, estado HSTS y catálogo de CAs soportadas |
| `POST` | `/api/v1/tls/renew` | Fuerza renovación inmediata de certificado y recarga atómica |
| `GET` | `/api/v1/intel` | Conteos de feeds de amenazas, rastreadores de IA y VPN/Tor (`vpn_detection_enabled`, `vpn_entries`, `vpn_cache_size`, `reputation_cache_size`), fechas de actualización y estado por feed (`threat`, `ai`, `vpn`) |
| `POST` | `/api/v1/intel/refresh` | Refresca de inmediato todos los feeds de amenazas, VPN e IA |
| `GET` | `/api/v1/rules/remote` | URLs de reglas remotas, conteos de reglas cargadas, estado de caché y últimos errores |
| `POST` | `/api/v1/rules/remote/refresh` | Descarga las URLs de reglas remotas y recarga el motor WAF atómicamente |
| `GET` | `/api/v1/config` | Vuelca la configuración activa en ejecución (oculta `secret`, `admin_token`, `key_password`, `eab_hmac_key` y la contraseña de Redis) |
| `PUT` | `/api/v1/config` | Valida y reemplaza la configuración activa en ejecución. `secret`, `admin_token`, `key_password` y `eab_hmac_key` conservan su valor actual si se envían ocultos o vacíos, o no se envían, así que un `PUT` no puede quitar `admin_token` para pasar al archivo de token (quítalo de la configuración y reinicia). Una contraseña de Redis oculta se restaura; una URL de Redis que no puede conservarla recibe `422` |
| `GET` | `/api/v1/sites` | Lista sitios web configurados y políticas WAF |
| `POST` | `/api/v1/sites` | Añade un sitio web en tiempo de ejecución (`201 Created`) |
| `GET` | `/api/v1/sites/{domain}` | Inspecciona la configuración de un sitio web |
| `PUT` | `/api/v1/sites/{domain}` | Reemplaza la configuración de un sitio web |
| `PATCH` | `/api/v1/sites/{domain}` | Parchea en vivo `verify_level`, `protect`, `difficulty`, `clearance_ttl`, `upstreams`, `rate_limit`, `rules`, `remote_rules`, `routes`, `headers`, `auth`, `clear_auth`, `mascot`, `clear_mascot` o `rule_sources` |
| `DELETE` | `/api/v1/sites/{domain}` | Elimina un sitio web (`204 No Content`; devuelve `409 Conflict` en el último sitio restante cuando ni SSH ni Minecraft están activos) |
| `GET` | `/api/v1/sites/{domain}/rules` | Lista reglas personalizadas locales de un sitio web |
| `POST` | `/api/v1/sites/{domain}/rules` | Añade una regla personalizada (`201 Created`) |
| `PUT` | `/api/v1/sites/{domain}/rules` | Reemplaza todas las reglas personalizadas de un sitio web |
| `DELETE` | `/api/v1/sites/{domain}/rules/{index_or_name}` | Elimina una regla personalizada por índice numérico o por `name` (`204 No Content`) |
| `GET` | `/api/v1/minecraft/console` | Devuelve una instantánea JSON de la consola (`running`, `pid`, `console_enabled`, `lines`) o un flujo SSE en vivo (`?stream=1` / `Accept: text/event-stream`), admitiendo `?since=<seq>` (`Last-Event-ID`) y `?limit=<n>`; devuelve `403 console_disabled` si está desactivada |
| `POST` | `/api/v1/minecraft/console` | Ejecuta `{"command":"..."}` en la consola gestionada del servidor de Minecraft (admite `"start"` cuando está pausado tras un `stop` manual); devuelve `403 console_disabled` si está desactivada o `409 not_running` si está detenido |

### Ejemplos de mitigación en vivo

```bash
TOKEN=$(sudo cat /var/lib/gymbag/certs/admin_token)   # servicio empaquetado; si no, <cert_dir>/admin_token o tu admin_token

# Endurecer app.example.com a verify level 0 con una ventana de autorización de 30 minutos
curl -X PATCH -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/sites/app.example.com \
  -H "Content-Type: application/json" \
  -d '{"verify_level": 0, "difficulty": 5, "clearance_ttl": 1800}'

# Parchear rutas por path, cabeceras de respuesta y fuentes de reglas locales en vivo
curl -X PATCH -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/sites/app.example.com \
  -H "Content-Type: application/json" \
  -d '{"routes": [{"path": "/static/*", "strip_prefix": "/static", "root": "./dist", "browse": true}], "headers": {"X-Served-By": "gymbag"}, "rule_sources": [{"source": "./rules.d", "dynamic": true}]}'

# Bloquear un CIDR abusivo sin editar Gymbagfile
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/sites/app.example.com/rules \
  -H "Content-Type: application/json" \
  -d '{"name": "drop-abusive-subnet", "action": "block", "ips": ["198.51.100.0/24"]}'

# Refrescar reglas remotas y feeds de amenazas/VPN/IA
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/rules/remote/refresh
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/intel/refresh
```

## Estado compartido en Redis

Gymbag incluye un cliente Redis RESP2 en Go puro compatible con URLs `redis://` y `rediss://`. Apunta `redis` (o `GYMBAG_REDIS_URL`) a tu instancia de Redis para compartir:

- Desafíos PoW HTTP y de puerta de un solo uso (`gymbag:challenge:<id>`)
- Límites de tasa por IP con ventana fija (`gymbag:rate:<key>`)
- Tickets de verificación en navegador para SSH y Minecraft (`gymbag:ticket:<token>`) y autorizaciones IP (`gymbag:clearance:<service>:<ip>`)

Si Redis no es accesible al arrancar, Gymbag registra una advertencia y recurre a su almacén en memoria acotado de 64 shards (que desaloja automáticamente las entradas caducadas y las más antiguas de desafíos y tickets de puerta). Consulta la [guía de Docker, Podman y contenedores](/es/guide/docker) para levantar una pila Compose lista para ejecutarse.
