import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { dirname, relative, resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

const webRoot = process.cwd();
const srcRoot = resolve(webRoot, 'src');
const mockDir = resolve(webRoot, 'mock');

const IMPORT_RE = /(?:import|export)\s+(?:type\s+)?(?:[^'"]*?\s+from\s+)?['"]([^'"]+)['"]|import\(\s*['"]([^'"]+)['"]\s*\)/g;

function resolveImport(fromFile: string, specifier: string): string | null {
  if (!specifier.startsWith('.')) return null;
  const base = resolve(dirname(fromFile), specifier);
  const candidates = [
    base,
    `${base}.ts`,
    `${base}.tsx`,
    `${base}.js`,
    `${base}.jsx`,
    resolve(base, 'index.ts'),
    resolve(base, 'index.tsx'),
  ];
  for (const candidate of candidates) {
    if (existsSync(candidate) && statSync(candidate).isFile()) return candidate;
  }
  return null;
}

function specifiers(source: string): string[] {
  return Array.from(source.matchAll(IMPORT_RE), (match) => match[1] ?? match[2] ?? '');
}

function productionGraph(entries: string[]): Map<string, string[]> {
  const graph = new Map<string, string[]>();
  const queue = [...entries];
  while (queue.length > 0) {
    const file = queue.shift()!;
    if (graph.has(file)) continue;
    if (!existsSync(file)) continue;
    const deps = specifiers(readFileSync(file, 'utf8'))
      .map((specifier) => resolveImport(file, specifier))
      .filter((dep): dep is string => dep !== null && /\.(?:[cm]?[jt]sx?)$/.test(dep));
    graph.set(file, deps);
    queue.push(...deps);
  }
  return graph;
}

function isMockPath(file: string): boolean {
  const rel = relative(webRoot, file).split('\\').join('/');
  return rel === 'mock' || rel.startsWith('mock/') || rel.includes('/mock/engine') || rel.includes('/mock/fixtures');
}

function mockSpecifiers(files: Array<{ file: string; source: string }>): string[] {
  const found: string[] = [];
  for (const { file, source } of files) {
    for (const specifier of specifiers(source)) {
      if (/(?:^|\/)mock(?:\/|$)|mock\/engine|mock\/fixtures|mockFetch/.test(specifier)) {
        found.push(`${relative(webRoot, file)} -> ${specifier}`);
      }
    }
  }
  return found;
}

describe('mock runtime boundary', () => {
  it('keeps mock engine, fixtures, fetch adapter and server under web/mock and out of web/src', () => {
    expect(existsSync(resolve(srcRoot, 'mock'))).toBe(false);
    expect(readdirSync(mockDir).sort()).toEqual(['engine.ts', 'fixtures.ts', 'mockFetch.ts', 'node-server.ts', 'vitePlugin.ts']);
    const pkg = JSON.parse(readFileSync(resolve(webRoot, 'package.json'), 'utf8')) as { scripts: Record<string, string> };
    expect(pkg.scripts.mock).toBe('tsx mock/node-server.ts');
  });

  it('production dependency graph from src/main.tsx never reaches mock modules', () => {
    const entries = [resolve(srcRoot, 'main.tsx'), resolve(srcRoot, 'App.tsx')];
    const graph = productionGraph(entries);
    expect(graph.size).toBeGreaterThan(10);
    const reachedMock = Array.from(graph.keys()).filter(isMockPath);
    expect(reachedMock).toEqual([]);
    const files = Array.from(graph.entries()).map(([file, deps]) => ({
      file,
      source: readFileSync(file, 'utf8') + '\n' + deps.join('\n'),
    }));
    expect(mockSpecifiers(files)).toEqual([]);
    for (const file of graph.keys()) {
      const source = readFileSync(file, 'utf8');
      expect(source).not.toContain('MockControlPlane');
      expect(source).not.toContain('createMockFetch');
      expect(source).not.toContain('__AVARI_MOCK_CP__');
    }
  });

  it('flags mock imports as a negative fixture', () => {
    const leaked = mockSpecifiers([
      { file: resolve(srcRoot, 'example.ts'), source: `import { MockControlPlane } from '../mock/engine';` },
      { file: resolve(srcRoot, 'example2.ts'), source: `const mod = await import('../mock/mockFetch');` },
    ]);
    expect(leaked).toHaveLength(2);
  });

  it('loads the mock Vite plugin only for dev/preview, not production build config', () => {
    const config = readFileSync(resolve(webRoot, 'vite.config.ts'), 'utf8');
    expect(config).not.toMatch(/import\s+[^;]*from\s+['"]\.\/mock\//);
    expect(config).toContain("if (command !== 'build')");
    expect(config).toContain("await import('./mock/vitePlugin')");
  });
});
