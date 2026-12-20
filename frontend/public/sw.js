// Service worker de Hadouken: solo muestra los avisos de las alertas (Web Push).
// No guarda nada en caché: la app siempre pide los datos al servidor.
// El servidor manda {title, body, url, tag} cifrado (backend/internal/notify).

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (event) => event.waitUntil(self.clients.claim()));

self.addEventListener('push', (event) => {
  let data = {};
  try {
    data = event.data ? event.data.json() : {};
  } catch {
    data = { title: 'Hadouken', body: event.data ? event.data.text() : '' };
  }
  const title = data.title || 'Hadouken';
  event.waitUntil(
    self.registration.showNotification(title, {
      body: data.body || '',
      tag: data.tag || undefined,
      icon: '/icon.svg',
      badge: '/icon.svg',
      lang: 'es-PY',
      data: { url: data.url || '/alertas' },
    }),
  );
});

// Al tocar el aviso se abre (o se enfoca) la página de la moneda o de divisas.
self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const target = new URL(event.notification.data?.url || '/alertas', self.location.origin);
  if (target.origin !== self.location.origin) {
    return;
  }
  event.waitUntil(
    self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((clients) => {
      for (const client of clients) {
        if (new URL(client.url).origin === target.origin && 'navigate' in client) {
          return client.focus().then(() => client.navigate(target.href));
        }
      }
      return self.clients.openWindow(target.href);
    }),
  );
});
