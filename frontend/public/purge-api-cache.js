// Remove authenticated responses stored by older versions of the PWA worker.
self.addEventListener('activate', (event) => {
  event.waitUntil(caches.delete('api-cache'));
});
