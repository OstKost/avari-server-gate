#!/usr/bin/env node
/**
 * После `vite build` собирает статические HTML-оболочки публичных страниц
 * с правильными title/description/OG для превью ссылок.
 *
 * keys.avari.dev и cp.avari.dev открывают одно приложение; канонические
 * публичные URL и картинки превью указывают на keys.avari.dev.
 */
import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const WEB_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const DIST = resolve(WEB_ROOT, 'dist');
const ORIGIN = 'https://keys.avari.dev';

const PAGES = {
  home: {
    output: 'index.html',
    path: '/',
    title: 'Avari Keys — личный кабинет и ключи доступа',
    description:
      'Avari Keys — кабинет для управления доступом и ключами Avari Gate: AmneziaWG, Hysteria2, Mieru, каскады Entry → Exit и Telegram Mini App.',
    image: '/og/avari-keys-home.png',
    imageAlt: 'Avari Keys — ключи, серверы и доступ в одном кабинете',
  },
  mcpGuide: {
    output: 'mcp-guide.html',
    path: '/mcp-guide',
    title: 'MCP для AI-агентов — Avari Keys',
    description:
      'Как подключить AI-агента к Avari Keys по MCP: создать токен, указать URL сервера, настроить Claude Code или Cursor и подтвердить заявку в кабинете.',
    image: '/og/avari-keys-mcp-guide.png',
    imageAlt: 'MCP для AI-агентов — инструкция по подключению к Avari Keys',
  },
};

function esc(value) {
  return String(value)
    .replaceAll('&', '&amp;')
    .replaceAll('"', '&quot;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;');
}

function renderSeo(page) {
  const url = `${ORIGIN}${page.path}`;
  const image = `${ORIGIN}${page.image}`;
  const title = esc(page.title);
  const description = esc(page.description);
  const imageAlt = esc(page.imageAlt);
  return [
    `<title>${title}</title>`,
    `<meta name="description" content="${description}" />`,
    `<link rel="canonical" href="${url}" />`,
    `<meta property="og:type" content="website" />`,
    `<meta property="og:locale" content="ru_RU" />`,
    `<meta property="og:site_name" content="Avari Keys" />`,
    `<meta property="og:title" content="${title}" />`,
    `<meta property="og:description" content="${description}" />`,
    `<meta property="og:url" content="${url}" />`,
    `<meta property="og:image" content="${image}" />`,
    `<meta property="og:image:type" content="image/png" />`,
    `<meta property="og:image:width" content="1200" />`,
    `<meta property="og:image:height" content="630" />`,
    `<meta property="og:image:alt" content="${imageAlt}" />`,
    `<meta name="twitter:card" content="summary_large_image" />`,
    `<meta name="twitter:title" content="${title}" />`,
    `<meta name="twitter:description" content="${description}" />`,
    `<meta name="twitter:image" content="${image}" />`,
    `<meta name="twitter:image:alt" content="${imageAlt}" />`,
  ].join('\n    ');
}

function fail(message) {
  console.error(`generate-static-pages: ${message}`);
  process.exit(1);
}

function readPngSize(file) {
  const buf = readFileSync(file);
  const signature = '89504e470d0a1a0a';
  if (buf.subarray(0, 8).toString('hex') !== signature) fail(`${file}: не PNG`);
  return { width: buf.readUInt32BE(16), height: buf.readUInt32BE(20) };
}

if (!existsSync(resolve(DIST, 'index.html'))) fail('dist/index.html не найден — сначала выполните vite build');

const required = [
  'favicon.ico',
  'favicon.svg',
  'favicon-16x16.png',
  'favicon-32x32.png',
  'apple-touch-icon.png',
  'icon-192.png',
  'icon-512.png',
  'icon-maskable-512.png',
  'manifest.webmanifest',
  'robots.txt',
  'sitemap.xml',
  ...Object.values(PAGES).map((page) => page.image.replace(/^\//, '')),
];
for (const rel of required) {
  if (!existsSync(resolve(DIST, rel))) fail(`в dist отсутствует ${rel}`);
}
for (const page of Object.values(PAGES)) {
  const size = readPngSize(resolve(DIST, page.image.replace(/^\//, '')));
  if (size.width !== 1200 || size.height !== 630) {
    fail(`${page.image}: ожидается 1200x630, получено ${size.width}x${size.height}`);
  }
}

const template = readFileSync(resolve(DIST, 'index.html'), 'utf8');
const marker = /<!--SEO_START-->[\s\S]*?<!--SEO_END-->/;
if (!marker.test(template)) fail('в dist/index.html нет блока <!--SEO_START-->…<!--SEO_END-->');
if (!template.includes('id="root"')) fail('в dist/index.html нет #root');

for (const page of Object.values(PAGES)) {
  const html = template.replace(marker, `<!--SEO_START-->\n    ${renderSeo(page)}\n    <!--SEO_END-->`);
  writeFileSync(resolve(DIST, page.output), html);
  // Контрольные проверки результата.
  if (!html.includes(`<link rel="canonical" href="${ORIGIN}${page.path}" />`)) fail(`${page.output}: canonical не совпадает`);
  if (!html.includes(`<meta property="og:image" content="${ORIGIN}${page.image}" />`)) fail(`${page.output}: og:image не совпадает`);
  if (html.includes('<!--SEO_START-->') === false) fail(`${page.output}: потеряны SEO-маркеры`);
  console.log(`generate-static-pages: ${page.output} → ${ORIGIN}${page.path}`);
}
