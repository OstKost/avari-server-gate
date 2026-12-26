import type { CSSProperties } from 'react';
import angmar from '../ds/assets/nodes/angmar.webp';
import bree from '../ds/assets/nodes/bree.webp';
import dolguldur from '../ds/assets/nodes/dolguldur.webp';
import entmoot from '../ds/assets/nodes/entmoot.webp';
import fangorn from '../ds/assets/nodes/fangorn.webp';
import isengard from '../ds/assets/nodes/isengard.webp';
import m1nas from '../ds/assets/nodes/m1nas.webp';
import mithlond from '../ds/assets/nodes/mithlond.webp';
import mirkwood from '../ds/assets/nodes/mirkwood.webp';
import moriaDoors from '../ds/assets/nodes/moria-doors.webp';
import narsil from '../ds/assets/nodes/narsil.webp';
import rivendell from '../ds/assets/nodes/rivendell.webp';

/** Фоновые сцены узлов (те же кадры, что на node-site), сжатые под карточки ЛК. */
const NODE_ART: Record<string, string> = {
  angmar,
  bree,
  dolguldur,
  entmoot,
  fangorn,
  isengard,
  m1nas,
  mithlond,
  mirkwood,
  'moria-doors': moriaDoors,
  narsil,
  rivendell,
};

const NODE_SLUGS: Record<string, string> = {
  angmar: 'angmar',
  bree: 'bree',
  dolguldur: 'dolguldur',
  'dol-guldur': 'dolguldur',
  entmoot: 'entmoot',
  fangorn: 'fangorn',
  isengard: 'isengard',
  m1nas: 'm1nas',
  mithlond: 'mithlond',
  mirkwood: 'mirkwood',
  moria: 'moria-doors',
  'moria-doors': 'moria-doors',
  narsil: 'narsil',
  rivendell: 'rivendell',
};

export function serverArtSlug(nameOrSlug: string | null | undefined): string | null {
  if (!nameOrSlug) return null;
  const key = nameOrSlug.trim().toLowerCase().replace(/[_\s]+/g, '-');
  const slug = NODE_SLUGS[key];
  return slug && NODE_ART[slug] ? slug : null;
}

export function serverArtFor(nameOrSlug: string | null | undefined): string | null {
  const slug = serverArtSlug(nameOrSlug);
  return slug ? (NODE_ART[slug] ?? null) : null;
}

/** Инлайн-переменная `--server-art` для CSS-фона карточки. */
export function serverArtStyle(nameOrSlug: string | null | undefined): CSSProperties | undefined {
  const url = serverArtFor(nameOrSlug);
  if (!url) return undefined;
  return { '--server-art': `url("${url}")` } as CSSProperties;
}
