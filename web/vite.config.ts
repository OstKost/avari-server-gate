import type { Plugin } from 'vite';
import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';
import { mockControlPlanePlugin } from './mock/vitePlugin';
import {
  CONTENT_SECURITY_POLICY,
  DEV_CONTENT_SECURITY_POLICY,
  REFERRER_POLICY,
  SECURITY_HEADERS,
} from './src/security/csp';

function securityPlugin(): Plugin {
  return {
    name: 'avari-security-headers',
    transformIndexHtml: {
      order: 'pre',
      handler(html, ctx) {
        // В прод-сборке CSP и Referrer-Policy попадают в статический index.html.
        // В dev CSP отдаётся HTTP-заголовком (см. configureServer), чтобы не блокировать React Refresh.
        if (ctx.server) return html;
        const meta = [
          `<meta http-equiv="Content-Security-Policy" content="${CONTENT_SECURITY_POLICY}" />`,
          `<meta name="referrer" content="${REFERRER_POLICY}" />`,
        ].join('\n    ');
        return html.replace('<!--SECURITY_META-->', meta);
      },
    },
    configureServer(server) {
      server.middlewares.use((_req, res, next) => {
        res.setHeader('Content-Security-Policy', DEV_CONTENT_SECURITY_POLICY);
        res.setHeader('Referrer-Policy', REFERRER_POLICY);
        res.setHeader('X-Content-Type-Options', 'nosniff');
        res.setHeader('X-Frame-Options', 'DENY');
        next();
      });
    },
    configurePreviewServer(server) {
      server.middlewares.use((_req, res, next) => {
        for (const [key, value] of Object.entries(SECURITY_HEADERS)) res.setHeader(key, value);
        next();
      });
    },
  };
}

export default defineConfig({
  plugins: [react(), securityPlugin(), mockControlPlanePlugin()],
  server: {
    port: 5173,
    strictPort: true,
  },
  preview: {
    port: 4173,
    strictPort: true,
  },
  build: {
    target: 'es2022',
    sourcemap: false,
  },
  test: {
    environment: 'jsdom',
    globals: false,
    setupFiles: ['./tests/setup.ts'],
    css: false,
    restoreMocks: true,
    testTimeout: 10000,
  },
});
