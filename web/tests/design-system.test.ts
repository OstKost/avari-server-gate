import { existsSync, lstatSync, readFileSync, readdirSync, readlinkSync, statSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

const webRoot = process.cwd();
const repoRoot = resolve(webRoot, '..');
const runtimeCss = resolve(webRoot, 'src/ds/css');
const archiveRoot = resolve(repoRoot, 'docs/design');

function walkArchive(dir: string): { symlinks: string[]; files: string[] } {
  const symlinks: string[] = [];
  const files: string[] = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = resolve(dir, entry.name);
    if (entry.isSymbolicLink()) {
      symlinks.push(full);
      files.push(full);
    } else if (entry.isDirectory()) {
      const nested = walkArchive(full);
      symlinks.push(...nested.symlinks);
      files.push(...nested.files);
    } else {
      files.push(full);
    }
  }
  return { symlinks, files };
}

function tokenMap(css: string): Map<string, string> {
  const map = new Map<string, string>();
  for (const match of css.matchAll(/(--[a-zA-Z0-9_-]+)\s*:\s*([^;]+);/g)) {
    map.set(match[1]!, match[2]!.trim());
  }
  return map;
}

function tokenDrift(runtime: string, archive: string): string[] {
  const a = tokenMap(runtime);
  const b = tokenMap(archive);
  const drift: string[] = [];
  for (const key of new Set([...a.keys(), ...b.keys()])) {
    if (a.get(key) !== b.get(key)) {
      drift.push(`${key}: runtime=${a.get(key) ?? '<missing>'} archive=${b.get(key) ?? '<missing>'}`);
    }
  }
  return drift.sort();
}

describe('design system single runtime source', () => {
  it('moved legacy prototypes out of repository root into docs/design', () => {
    expect(existsSync(resolve(repoRoot, 'design-system'))).toBe(false);
    expect(existsSync(resolve(archiveRoot, 'index.html'))).toBe(true);
    const readme = readFileSync(resolve(archiveRoot, 'README.md'), 'utf8');
    expect(readme).toMatch(/историческ/i);
    expect(readme).toContain('web/src/ds');
  });

  it('archived tokens stay synchronized with web/src/ds and detect drift', () => {
    const runtime = readFileSync(resolve(runtimeCss, 'tokens.css'), 'utf8');
    const archive = readFileSync(resolve(archiveRoot, 'css/tokens.css'), 'utf8');
    expect(archive).toBe(runtime);
    expect(tokenDrift(runtime, archive)).toEqual([]);
    expect(tokenDrift('--color-bg-canvas: #06141B;', '--color-bg-canvas: #FFFFFF;')).toEqual([
      '--color-bg-canvas: runtime=#06141B archive=#FFFFFF',
    ]);
    expect(tokenDrift('--a: 1;', '--a: 1;\n--b: 2;')).toEqual(['--b: runtime=<missing> archive=2']);
  });

  it('links archive fonts and shared CSS to runtime without duplicate copies', () => {
    const runtimeFonts = readdirSync(resolve(webRoot, 'src/ds/fonts')).sort();
    const archiveFontsDir = resolve(archiveRoot, 'fonts');
    const fontsDirStat = lstatSync(archiveFontsDir);
    expect(fontsDirStat.isSymbolicLink()).toBe(false);
    expect(fontsDirStat.isDirectory()).toBe(true);
    const archiveFonts = readdirSync(archiveFontsDir).sort();
    expect(archiveFonts).toEqual(runtimeFonts);
    for (const font of runtimeFonts) {
      const archived = resolve(archiveFontsDir, font);
      expect(lstatSync(archived).isSymbolicLink(), font).toBe(true);
      expect(readlinkSync(archived), font).toBe(`../../../web/src/ds/fonts/${font}`);
      expect(readFileSync(archived)).toEqual(readFileSync(resolve(webRoot, 'src/ds/fonts', font)));
    }
    for (const shared of ['base.css', 'fonts.css', 'hub.css', 'motion-lab.css', 'tokens.css']) {
      const archived = resolve(archiveRoot, 'css', shared);
      expect(lstatSync(archived).isSymbolicLink(), shared).toBe(true);
      expect(readlinkSync(archived), shared).toBe(`../../../web/src/ds/css/${shared}`);
      expect(readFileSync(archived)).toEqual(readFileSync(resolve(runtimeCss, shared)));
    }
  });

  it('keeps archive symlinks as non-dangling files only and resolves relative asset references', () => {
    const nodesDir = resolve(archiveRoot, 'assets', 'nodes');
    expect(lstatSync(nodesDir).isSymbolicLink()).toBe(false);
    expect(lstatSync(nodesDir).isDirectory()).toBe(true);
    const runtimeNodeAssets = readdirSync(resolve(webRoot, 'src/ds/assets/nodes')).sort();
    expect(readdirSync(nodesDir).sort()).toEqual(runtimeNodeAssets);
    for (const node of runtimeNodeAssets) {
      const archived = resolve(nodesDir, node);
      expect(lstatSync(archived).isSymbolicLink(), node).toBe(true);
      expect(readlinkSync(archived), node).toBe(`../../../../web/src/ds/assets/nodes/${node}`);
      expect(readFileSync(archived)).toEqual(readFileSync(resolve(webRoot, 'src/ds/assets/nodes', node)));
    }

    const { symlinks, files } = walkArchive(archiveRoot);
    expect(symlinks.length).toBeGreaterThan(0);
    for (const link of symlinks) {
      expect(lstatSync(link).isSymbolicLink(), link).toBe(true);
      expect(existsSync(link), `dangling symlink ${link}`).toBe(true);
      expect(statSync(link).isFile(), `directory symlink ${link}`).toBe(true);
    }

    const refRe = /(?:src|href)="([^"]+)"|url\(\s*['"]?([^'")]+)['"]?\s*\)/g;
    for (const file of files.filter((candidate) => /\.(?:html|css)$/.test(candidate))) {
      const source = readFileSync(file, 'utf8');
      for (const match of source.matchAll(refRe)) {
        const ref = (match[1] ?? match[2] ?? '').trim();
        if (!ref || /^(?:#|https?:|mailto:|data:|javascript:|\/\/|\/)/.test(ref)) continue;
        const target = resolve(dirname(file), ref.split(/[?#]/)[0]!);
        expect(existsSync(target), `${file} -> ${ref}`).toBe(true);
      }
    }
  });

  it('runtime entry imports design tokens only from src/ds and legacy styles are archived', () => {
    const main = readFileSync(resolve(webRoot, 'src/main.tsx'), 'utf8');
    expect(main).toContain("import './ds/css/tokens.css';");
    expect(main).not.toMatch(/design\/|design-system/);
    expect(existsSync(resolve(webRoot, 'src/styles.css'))).toBe(false);
    expect(existsSync(resolve(archiveRoot, 'legacy-styles.css'))).toBe(true);
  });
});
