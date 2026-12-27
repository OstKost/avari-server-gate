import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

const webRoot = process.cwd();
const publicDir = resolve(webRoot, 'public');

function pngSize(path: string): { width: number; height: number } {
  const buf = readFileSync(path);
  expect(buf.subarray(0, 8).toString('hex')).toBe('89504e470d0a1a0a');
  return { width: buf.readUInt32BE(16), height: buf.readUInt32BE(20) };
}

describe('Avari Keys brand assets and public metadata', () => {
  it('index.html has Avari Keys title, description, canonical and Open Graph preview', () => {
    const html = readFileSync(resolve(webRoot, 'index.html'), 'utf8');
    expect(html).toContain('<title>Avari Keys — личный кабинет и ключи доступа</title>');
    expect(html).toContain('name="description" content="Avari Keys —');
    expect(html).toContain('<link rel="canonical" href="https://keys.avari.dev/" />');
    expect(html).toContain('<meta property="og:site_name" content="Avari Keys" />');
    expect(html).toContain('<meta property="og:image" content="https://keys.avari.dev/og/avari-keys-home.png" />');
    expect(html).toContain('<meta name="twitter:card" content="summary_large_image" />');
    expect(html).toContain('<link rel="manifest" href="/manifest.webmanifest" />');
    expect(html).toContain('<!--SEO_START-->');
    expect(html).not.toContain('Avari.Gate');
  });

  it('manifest references existing icons, including a maskable icon', () => {
    const manifest = JSON.parse(readFileSync(resolve(publicDir, 'manifest.webmanifest'), 'utf8')) as {
      name: string;
      short_name: string;
      start_url: string;
      icons: Array<{ src: string; sizes: string; purpose?: string }>;
    };
    expect(manifest.name).toBe('Avari Keys');
    expect(manifest.short_name).toBe('Avari Keys');
    expect(manifest.start_url).toBe('/app');
    for (const icon of manifest.icons) {
      expect(existsSync(resolve(publicDir, icon.src.replace(/^\//, ''))), icon.src).toBe(true);
    }
    expect(manifest.icons.some((icon) => icon.purpose === 'maskable')).toBe(true);
  });

  it('favicons, apple-touch icon, manifest and OG cards exist with expected sizes', () => {
    for (const file of [
      'favicon.ico',
      'favicon.svg',
      'favicon-16x16.png',
      'favicon-32x32.png',
      'apple-touch-icon.png',
      'icon-192.png',
      'icon-512.png',
      'icon-maskable-512.png',
      'robots.txt',
      'sitemap.xml',
    ]) {
      expect(existsSync(resolve(publicDir, file)), file).toBe(true);
    }
    expect(pngSize(resolve(publicDir, 'apple-touch-icon.png'))).toEqual({ width: 180, height: 180 });
    expect(pngSize(resolve(publicDir, 'icon-192.png'))).toEqual({ width: 192, height: 192 });
    expect(pngSize(resolve(publicDir, 'icon-512.png'))).toEqual({ width: 512, height: 512 });
    expect(pngSize(resolve(publicDir, 'icon-maskable-512.png'))).toEqual({ width: 512, height: 512 });
    expect(pngSize(resolve(publicDir, 'og/avari-keys-home.png'))).toEqual({ width: 1200, height: 630 });
    expect(pngSize(resolve(publicDir, 'og/avari-keys-mcp-guide.png'))).toEqual({ width: 1200, height: 630 });
  });
});
