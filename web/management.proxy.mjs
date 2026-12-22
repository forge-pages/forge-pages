// Dev cookies stay on localhost across ports. Only translate requests that
// originated on this Angular dev server, never arbitrary browser origins.
const target = 'http://localhost:8080';
export default Object.fromEntries(
  ['/api/**', '/auth/**'].map((path) => [
    path,
    {
      target,
      changeOrigin: true,
      configure(proxy) {
        proxy.on('proxyReq', (upstream, request) => {
          if (request.headers.origin === 'http://localhost:4200' && request.headers.host === 'localhost:4200') {
            upstream.setHeader('Origin', target);
          }
        });
      },
    },
  ]),
);
