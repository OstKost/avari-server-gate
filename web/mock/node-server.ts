import http from 'node:http';
import { MockControlPlane } from '../src/mock/engine';
import { createMockMiddleware } from './vitePlugin';

const port = Number(process.env.MOCK_PORT ?? 8787);
const host = process.env.MOCK_HOST ?? '127.0.0.1';
const engine = new MockControlPlane();
const middleware = createMockMiddleware(engine);

const server = http.createServer((req, res) => {
  middleware(req, res, () => {
    res.statusCode = 404;
    res.setHeader('Content-Type', 'application/json; charset=utf-8');
    res.end(JSON.stringify({ error: { code: 'NOT_FOUND', message: 'Mock CP: route not found' } }));
  }).catch(() => {
    if (!res.headersSent) {
      res.statusCode = 500;
      res.end('mock error');
    }
  });
});

server.listen(port, host, () => {
  console.log(`Mock Control Plane listening on http://${host}:${port}`);
  console.log('Scenarios: POST /__mock__/scenario {"action":"node_unavailable","node":"rivendell"}');
});
