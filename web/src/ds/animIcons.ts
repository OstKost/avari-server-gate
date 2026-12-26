import { ICONS } from './icons';

export const TRACE_DURATION = 750;
export const TRACE_STAGGER = 90;

function animFilter(id: string) {
  return '<filter id="' + id + '-g" x="-2" y="-2" width="5" height="5" filterUnits="objectBoundingBox"><feGaussianBlur stdDeviation="1.1" result="b"/><feMerge><feMergeNode in="b"/><feMergeNode in="SourceGraphic"/></feMerge></filter>';
}
function animTip(id: string) {
  return '<circle class="ni-tip" r="1.35" cx="0" cy="0" filter="url(#' + id + '-g)"/>';
}
function traceLayer(markup: string) {
  return markup.replace(/^<(\w+)/, '<$1 class="ni-stroke ni-cut" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"');
}
function shapeIconSpec(shapes: string[], strokes: string[]) {
  return function (id: string): string {
    const mask = '<mask id="' + id + '-m" maskUnits="userSpaceOnUse" x="-2" y="-2" width="28" height="28">'
      + '<g fill="#fff" stroke="none">' + shapes.join('') + '</g>'
      + '<g fill="none" stroke="#000" stroke-linecap="round" stroke-linejoin="round" stroke-width="2.4">' + strokes.join('') + '</g>'
      + '</mask>';
    return '<defs>' + mask + animFilter(id) + '</defs>'
      + '<g class="ni-fill" mask="url(#' + id + '-m)"><g fill="currentColor" stroke="currentColor" stroke-width="1.9" stroke-linejoin="round">' + shapes.join('') + '</g></g>'
      + shapes.concat(strokes).map(traceLayer).join('')
      + animTip(id);
  };
}
function strokeIconSpec(paths: string[]) {
  return function (id: string): string {
    return '<defs>' + animFilter(id) + '</defs>'
      + paths.map(function (d) {
        return '<path class="ni-stroke" d="' + d + '" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/>';
      }).join('')
      + animTip(id);
  };
}

const ANIM_ICON_SPECS: Record<string, (id: string) => string> = {
  key: function (id) {
    const shaft = 'M11.7 11.7 19.8 19.8';
    const tooth1 = 'M15.4 15.4l2-2';
    const tooth2 = 'M17.8 17.8l2-2';
    return '<defs>'
      + '<mask id="' + id + '-m" maskUnits="userSpaceOnUse" x="-2" y="-2" width="28" height="28">'
      + '<circle cx="8.5" cy="8.5" r="4.5" fill="#fff"/>'
      + '<path d="' + shaft + '" fill="none" stroke="#fff" stroke-width="3.2" stroke-linecap="round"/>'
      + '<path d="' + tooth1 + '" fill="none" stroke="#fff" stroke-width="1.9" stroke-linecap="round"/>'
      + '<path d="' + tooth2 + '" fill="none" stroke="#fff" stroke-width="1.9" stroke-linecap="round"/>'
      + '<circle cx="8.5" cy="8.5" r="1.9" fill="#000"/>'
      + '</mask>' + animFilter(id) + '</defs>'
      + '<g class="ni-fill" mask="url(#' + id + '-m)">'
      + '<circle cx="8.5" cy="8.5" r="4.5" fill="currentColor"/>'
      + '<path d="' + shaft + '" fill="none" stroke="currentColor" stroke-width="3.2" stroke-linecap="round"/>'
      + '<path d="' + tooth1 + '" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>'
      + '<path d="' + tooth2 + '" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>'
      + '</g>'
      + '<circle class="ni-stroke ni-cut" cx="8.5" cy="8.5" r="4.5" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9"/>'
      + '<circle class="ni-stroke ni-cut" cx="8.5" cy="8.5" r="1.9" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9"/>'
      + '<path class="ni-stroke ni-cut" d="' + shaft + '" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>'
      + '<path class="ni-stroke ni-cut" d="' + tooth1 + '" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>'
      + '<path class="ni-stroke ni-cut" d="' + tooth2 + '" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>'
      + animTip(id);
  },
  wallet: function (id) {
    const body = 'M4 7a2 2 0 0 1 2-2h11a2 2 0 0 1 2 2v1h-2.5a2.5 2.5 0 0 0 0 5H19v3a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2z';
    const pocket = 'M19 8v5h-2.5a2.5 2.5 0 0 1 0-5H19';
    return '<defs>'
      + '<mask id="' + id + '-m" maskUnits="userSpaceOnUse" x="-2" y="-2" width="28" height="28">'
      + '<path d="' + body + '" fill="#fff"/>'
      + '<path d="' + pocket + '" fill="none" stroke="#000" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/>'
      + '</mask>' + animFilter(id) + '</defs>'
      + '<g class="ni-fill" mask="url(#' + id + '-m)"><path d="' + body + '" fill="currentColor" stroke="currentColor" stroke-linejoin="round" stroke-width="1.9"/></g>'
      + '<path class="ni-stroke ni-cut" d="' + body + '" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/>'
      + '<path class="ni-stroke ni-cut" d="' + pocket + '" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/>'
      + animTip(id);
  },
  route: shapeIconSpec(
    ['<circle cx="5.5" cy="18" r="2.6"/>', '<circle cx="12" cy="6" r="2.6"/>', '<circle cx="18.5" cy="18" r="2.6"/>'],
    ['<path d="M7.4 16 10.2 8.2"/>', '<path d="M13.8 8.2 16.6 16"/>']
  ),
  inbox: shapeIconSpec(
    ['<path d="M5.2 5.5h13.6A1.7 1.7 0 0 1 20.5 7.2v9.6a1.7 1.7 0 0 1-1.7 1.7H5.2a1.7 1.7 0 0 1-1.7-1.7V7.2a1.7 1.7 0 0 1 1.7-1.7z"/>'],
    ['<path d="M3.5 12.6h4.7l1.3 2.3h5l1.3-2.3h4.7"/>']
  ),
  activity: shapeIconSpec(
    ['<rect x="3.5" y="4.5" width="17" height="11.5" rx="2.2"/>'],
    ['<path d="M6.5 10.5h3l1.5-3 2.5 6 1.5-3h2.5"/>', '<path d="M9 20h6"/>', '<path d="M12 16v4"/>']
  ),
  server: shapeIconSpec(
    ['<rect x="4" y="4" width="16" height="6" rx="1.6"/>', '<rect x="4" y="14" width="16" height="6" rx="1.6"/>'],
    ['<path d="M7.2 7h.01"/>', '<path d="M11 7h5"/>', '<path d="M7.2 17h.01"/>', '<path d="M11 17h5"/>']
  ),
  grid: shapeIconSpec(
    ['<rect x="3" y="3" width="7" height="7" rx="1.5"/>', '<rect x="14" y="3" width="7" height="7" rx="1.5"/>', '<rect x="3" y="14" width="7" height="7" rx="1.5"/>', '<rect x="14" y="14" width="7" height="7" rx="1.5"/>'],
    []
  ),
  clock: shapeIconSpec(
    ['<circle cx="12" cy="12" r="9"/>'],
    ['<path d="M12 7v5l3 2"/>']
  ),
  'circle-check': shapeIconSpec(
    ['<circle cx="12" cy="12" r="9"/>'],
    ['<path d="m8 12 3 3 5-6"/>']
  ),
  'circle-x': shapeIconSpec(
    ['<circle cx="12" cy="12" r="9"/>'],
    ['<path d="m9 9 6 6"/>', '<path d="M15 9l-6 6"/>']
  ),
  archive: shapeIconSpec(
    ['<rect x="3" y="4" width="18" height="5" rx="1.6"/>', '<path d="M5 9h14v9.5a1.8 1.8 0 0 1-1.8 1.8H6.8A1.8 1.8 0 0 1 5 18.5z"/>'],
    ['<path d="M9.5 13h5"/>']
  ),
  terminal: shapeIconSpec(
    ['<rect x="3" y="4" width="18" height="16" rx="2.2"/>'],
    ['<path d="m7 9 3 3-3 3"/>', '<path d="M13 15h4"/>']
  ),
  file: shapeIconSpec(
    ['<path d="M6 3h8l4 4v14H6z"/>'],
    ['<path d="M14 3v4h4"/>', '<path d="M9 13h6"/>', '<path d="M9 17h4"/>']
  ),
  user: shapeIconSpec(
    ['<circle cx="12" cy="7" r="4"/>', '<path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2z"/>'],
    []
  ),
  'arrow-right': strokeIconSpec(['M5 12h14', 'M13 6l6 6-6 6']),
  moon: shapeIconSpec(
    ['<path d="M20.5 14.2A8.5 8.5 0 0 1 9.8 3.5a8.5 8.5 0 1 0 10.7 10.7z"/>'],
    []
  ),
  sun: function (id) {
    const shape = '<circle cx="12" cy="12" r="4"/>';
    const rays = '<path class="ni-stroke" d="M12 2v2.5M12 19.5V22M4.9 4.9l1.8 1.8M17.3 17.3l1.8 1.8M2 12h2.5M19.5 12H22M4.9 19.1l1.8-1.8M17.3 6.7l1.8-1.8" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>';
    return '<defs><mask id="' + id + '-m" maskUnits="userSpaceOnUse" x="-2" y="-2" width="28" height="28"><g fill="#fff" stroke="none">' + shape + '</g></mask>' + animFilter(id) + '</defs>'
      + '<g class="ni-fill" mask="url(#' + id + '-m)"><circle cx="12" cy="12" r="4" fill="currentColor" stroke="currentColor" stroke-width="1.9"/></g>'
      + '<circle class="ni-stroke ni-cut" cx="12" cy="12" r="4" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9"/>'
      + rays + animTip(id);
  },
  waves: strokeIconSpec([
    'M3 8c3-3 6 3 9 0s6-3 9 0',
    'M3 13c3-3 6 3 9 0s6-3 9 0',
    'M3 18c3-3 6 3 9 0s6-3 9 0'
  ])
};

Object.assign(ANIM_ICON_SPECS, {
  laptop: shapeIconSpec(
    ['<rect x="4" y="5" width="16" height="10" rx="1.8"/>'],
    ['<path d="M2 19h20l-2-4H4l-2 4Z"/>']
  ),
  phone: shapeIconSpec(
    ['<rect x="7" y="2" width="10" height="20" rx="2.5"/>'],
    ['<path d="M11 18h2"/>']
  ),
  tablet: shapeIconSpec(
    ['<rect x="4" y="2" width="16" height="20" rx="2.5"/>'],
    ['<path d="M10 18h4"/>']
  ),
  tv: shapeIconSpec(
    ['<rect x="3" y="5" width="18" height="12" rx="2"/>'],
    ['<path d="M8 21h8"/>', '<path d="M12 17v4"/>']
  ),
  'hard-drive': shapeIconSpec(
    ['<rect x="3" y="5" width="18" height="14" rx="2"/>'],
    ['<path d="M3 13h18"/>', '<path d="M7 16h.01"/>', '<path d="M11 16h2"/>']
  ),
  router: shapeIconSpec(
    ['<rect x="4" y="13" width="16" height="7" rx="2"/>'],
    ['<path d="M8 16.5h.01M12 16.5h.01"/>', '<path d="M7 13V9M17 13V9"/>', '<path d="M7 9a5 5 0 0 1 10 0"/>']
  ),
  globe: shapeIconSpec(
    ['<circle cx="12" cy="12" r="9"/>'],
    ['<path d="M3 12h18"/>', '<path d="M12 3c3 3 3 15 0 18"/>', '<path d="M12 3c-3 3-3 15 0 18"/>']
  ),
  bell: shapeIconSpec(
    ['<path d="M6 9a6 6 0 1 1 12 0c0 5 2 5 2 7H4c0-2 2-2 2-7Z"/>'],
    ['<path d="M10 20a2 2 0 0 0 4 0"/>']
  ),
  'shield-check': shapeIconSpec(
    ['<path d="M12 3 5 6v5c0 4.5 3 7.5 7 10 4-2.5 7-5.5 7-10V6l-7-3Z"/>'],
    ['<path d="m9 12 2 2 4-4"/>']
  ),
  'shield-alert': shapeIconSpec(
    ['<path d="M12 3 5 6v5c0 4.5 3 7.5 7 10 4-2.5 7-5.5 7-10V6l-7-3Z"/>'],
    ['<path d="M12 8v4M12 15h.01"/>']
  ),
  shield: shapeIconSpec(
    ['<path d="M12 3 5 6v5c0 4.5 3 7.5 7 10 4-2.5 7-5.5 7-10V6l-7-3Z"/>'],
    []
  ),
  sparkles: shapeIconSpec(
    ['<path d="m12 3 1.7 4.8L18.5 9.5l-4.8 1.7L12 16l-1.7-4.8L5.5 9.5l4.8-1.7L12 3Z"/>',
     '<path d="M19 15l.8 2.2L22 18l-2.2.8L19 21l-.8-2.2L16 18l2.2-.8L19 15Z"/>'],
    []
  ),
  qr: shapeIconSpec(
    ['<rect x="3" y="3" width="7" height="7" rx="1"/>', '<rect x="14" y="3" width="7" height="7" rx="1"/>',
     '<rect x="3" y="14" width="7" height="7" rx="1"/>', '<path d="M14 14h3v3h-3zM20 14h1M14 20h1M18 18h3v3h-3z"/>'],
    []
  ),
  plus: strokeIconSpec(['M12 5v14', 'M5 12h14']),
  download: strokeIconSpec(['M12 4v11', 'M8 11l4 4 4-4', 'M5 20h14']),
  refresh: strokeIconSpec(['M20 11a8 8 0 0 0-14-4L4 9', 'M4 4v5h5', 'M4 13a8 8 0 0 0 14 4l2-2', 'M20 20v-5h-5']),
  check: strokeIconSpec(['m5 12.5 4.5 4.5L19 7']),
  alert: shapeIconSpec(
    ['<path d="M12 4 3 20h18L12 4Z"/>'],
    ['<path d="M12 9v5M12 17h.01"/>']
  ),
  info: shapeIconSpec(
    ['<circle cx="12" cy="12" r="9"/>'],
    ['<path d="M12 11v5M12 8h.01"/>']
  ),
  search: strokeIconSpec(['M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14Z', 'm16.5 16.5 3.5 3.5']),
  zap: shapeIconSpec(
    ['<path d="M13 2 4 14h7l-1 8 9-12h-7l1-8Z"/>'],
    []
  ),
  swap: strokeIconSpec(['M7 4 3 8l4 4', 'M3 8h14', 'M17 20l4-4-4-4', 'M21 16H7']),
  send: shapeIconSpec(
    ['<path d="m21 3-9.5 9.5M21 3l-6 18-4.5-8.5L2 8l19-5Z"/>'],
    []
  )
});

const genericSpecCache: Record<string, (id: string) => string> = {};
function genericIconSpec(name: string): (id: string) => string {
  if (genericSpecCache[name]) return genericSpecCache[name];
  const raw = ICONS[name] || '';
  genericSpecCache[name] = function (id: string): string {
    const traced = raw.replace(/<(path|circle|rect|line|polyline|polygon|ellipse)\b/g, '<$1 class="ni-stroke" pathLength="1"');
    return '<defs>' + animFilter(id) + '</defs>' + traced + animTip(id);
  };
  return genericSpecCache[name];
}
function iconSpecFor(name: string) {
  if (!ICONS[name]) return null;
  return ANIM_ICON_SPECS[name] || genericIconSpec(name);
}

/* Индивидуальный характер движения иконок при наведении/клике.
   Трассировка контура общая, а transform-анимация подбирается по смыслу иконки. */
const ICON_MOTIONS: Record<string, { duration: number; easing?: string; keyframes: Keyframe[] }> = {
  bell: { duration: 900, easing: 'cubic-bezier(0.36, 0.07, 0.19, 0.97)', keyframes: [
    { transform: 'rotate(0deg)' }, { transform: 'rotate(13deg)' }, { transform: 'rotate(-11deg)' },
    { transform: 'rotate(7deg)' }, { transform: 'rotate(-4deg)' }, { transform: 'rotate(0deg)' }
  ] },
  laptop: { duration: 620, keyframes: [
    { transform: 'translateY(0) scale(1)' }, { transform: 'translateY(-2px) scale(1.05)' },
    { transform: 'translateY(0) scale(1)' }, { transform: 'translateY(-1px) scale(1.02)' }, { transform: 'translateY(0) scale(1)' }
  ] },
  phone: { duration: 620, keyframes: [
    { transform: 'rotate(0deg) translateX(0)' }, { transform: 'rotate(-8deg) translateX(-1px)' },
    { transform: 'rotate(7deg) translateX(1px)' }, { transform: 'rotate(-4deg) translateX(0)' }, { transform: 'rotate(0deg) translateX(0)' }
  ] },
  tablet: { duration: 680, keyframes: [
    { transform: 'rotate(0deg)' }, { transform: 'rotate(-5deg) scale(1.04)' }, { transform: 'rotate(4deg) scale(1.04)' },
    { transform: 'rotate(-2deg)' }, { transform: 'rotate(0deg)' }
  ] },
  'hard-drive': { duration: 700, keyframes: [
    { transform: 'scale(1)' }, { transform: 'scale(0.94)' }, { transform: 'scale(1.08)' }, { transform: 'scale(1)' }
  ] },
  router: { duration: 720, keyframes: [
    { transform: 'translateY(0) scale(1)' }, { transform: 'translateY(-1px) scale(1.07)' },
    { transform: 'translateY(0) scale(1)' }, { transform: 'translateY(-1px) scale(1.04)' }, { transform: 'translateY(0) scale(1)' }
  ] },
  tv: { duration: 620, keyframes: [
    { transform: 'scale(1)' }, { transform: 'scale(1.07) rotate(-1deg)' }, { transform: 'scale(0.97)' }, { transform: 'scale(1.03)' }, { transform: 'scale(1)' }
  ] },
  globe: { duration: 760, keyframes: [
    { transform: 'rotate(0deg) scale(1)' }, { transform: 'rotate(-10deg) scale(1.05)' },
    { transform: 'rotate(8deg) scale(1.05)' }, { transform: 'rotate(0deg) scale(1)' }
  ] },
  route: { duration: 700, keyframes: [
    { transform: 'translateX(0)' }, { transform: 'translateX(1.5px)' }, { transform: 'translateX(-1px)' }, { transform: 'translateX(0)' }
  ] },
  activity: { duration: 760, keyframes: [
    { transform: 'scale(1)' }, { transform: 'scale(1.14)' }, { transform: 'scale(0.96)' }, { transform: 'scale(1.06)' }, { transform: 'scale(1)' }
  ] },
  sparkles: { duration: 760, keyframes: [
    { transform: 'rotate(0deg) scale(1)' }, { transform: 'rotate(16deg) scale(1.14)' },
    { transform: 'rotate(-10deg) scale(0.96)' }, { transform: 'rotate(0deg) scale(1)' }
  ] },
  zap: { duration: 560, keyframes: [
    { transform: 'scale(1)' }, { transform: 'scale(1.18) rotate(-6deg)' }, { transform: 'scale(0.96)' }, { transform: 'scale(1)' }
  ] },
  key: { duration: 720, keyframes: [
    { transform: 'rotate(0deg) scale(1)' }, { transform: 'rotate(-14deg) scale(1.06)' },
    { transform: 'rotate(8deg) scale(1.04)' }, { transform: 'rotate(0deg) scale(1)' }
  ] },
  qr: { duration: 680, keyframes: [
    { transform: 'scale(1)' }, { transform: 'scale(0.94)' }, { transform: 'scale(1.07)' }, { transform: 'scale(1)' }
  ] },
  refresh: { duration: 850, keyframes: [
    { transform: 'rotate(0deg)' }, { transform: 'rotate(360deg)' }
  ] },
  download: { duration: 620, keyframes: [
    { transform: 'translateY(0)' }, { transform: 'translateY(-2px)' }, { transform: 'translateY(1px)' }, { transform: 'translateY(0)' }
  ] },
  copy: { duration: 560, keyframes: [
    { transform: 'translate(0,0)' }, { transform: 'translate(1.5px,-1.5px)' }, { transform: 'translate(0,0)' }
  ] },
  plus: { duration: 560, keyframes: [
    { transform: 'rotate(0deg) scale(1)' }, { transform: 'rotate(90deg) scale(1.1)' }, { transform: 'rotate(0deg) scale(1)' }
  ] },
  send: { duration: 620, keyframes: [
    { transform: 'translate(0,0) rotate(0deg)' }, { transform: 'translate(2px,-2px) rotate(-8deg)' }, { transform: 'translate(0,0) rotate(0deg)' }
  ] },
  alert: { duration: 620, keyframes: [
    { transform: 'translateX(0)' }, { transform: 'translateX(-2px) rotate(-5deg)' }, { transform: 'translateX(2px) rotate(5deg)' },
    { transform: 'translateX(-1px) rotate(-2deg)' }, { transform: 'translateX(0)' }
  ] },
  search: { duration: 620, keyframes: [
    { transform: 'rotate(0deg)' }, { transform: 'rotate(-10deg) translateX(-1px)' }, { transform: 'rotate(8deg) translateX(1px)' }, { transform: 'rotate(0deg)' }
  ] },
  check: { duration: 560, keyframes: [
    { transform: 'scale(1)' }, { transform: 'scale(1.22)' }, { transform: 'scale(0.95)' }, { transform: 'scale(1)' }
  ] },
  'circle-check': { duration: 600, keyframes: [
    { transform: 'scale(1)' }, { transform: 'scale(0.9)' }, { transform: 'scale(1.15)' }, { transform: 'scale(1)' }
  ] },
  eye: { duration: 620, keyframes: [
    { transform: 'scaleY(1)' }, { transform: 'scaleY(0.55) scaleX(1.04)' }, { transform: 'scaleY(1)' }
  ] },
  swap: { duration: 680, keyframes: [
    { transform: 'rotate(0deg)' }, { transform: 'rotate(180deg)' }, { transform: 'rotate(0deg)' }
  ] },
  sliders: { duration: 620, keyframes: [
    { transform: 'translateX(0)' }, { transform: 'translateX(2px)' }, { transform: 'translateX(-1px)' }, { transform: 'translateX(0)' }
  ] },
  lock: { duration: 620, keyframes: [
    { transform: 'rotate(0deg)' }, { transform: 'rotate(-8deg)' }, { transform: 'rotate(6deg)' }, { transform: 'rotate(0deg)' }
  ] },
  fingerprint: { duration: 700, keyframes: [
    { transform: 'scale(1)', opacity: 1 }, { transform: 'scale(0.94)', opacity: 0.7 }, { transform: 'scale(1.06)', opacity: 1 }, { transform: 'scale(1)' }
  ] },
  shield: { duration: 640, keyframes: [
    { transform: 'scale(1)' }, { transform: 'scale(1.08)' }, { transform: 'scale(0.97)' }, { transform: 'scale(1)' }
  ] },
  'shield-check': { duration: 680, keyframes: [
    { transform: 'scale(1)' }, { transform: 'scale(0.92)' }, { transform: 'scale(1.1)' }, { transform: 'scale(1)' }
  ] },
  'shield-alert': { duration: 680, keyframes: [
    { transform: 'scale(1)' }, { transform: 'scale(0.94) rotate(-3deg)' }, { transform: 'scale(1.1) rotate(3deg)' }, { transform: 'scale(1)' }
  ] },
  server: { duration: 680, keyframes: [
    { transform: 'translateY(0)' }, { transform: 'translateY(-1.5px) scale(1.04)' }, { transform: 'translateY(0)' }
  ] },
  clock: { duration: 720, keyframes: [
    { transform: 'rotate(0deg)' }, { transform: 'rotate(0deg)' }, { transform: 'rotate(18deg)' }, { transform: 'rotate(0deg)' }
  ] },
  'arrow-right': { duration: 600, keyframes: [
    { transform: 'translateX(0)' }, { transform: 'translateX(3px)' }, { transform: 'translateX(0)' }
  ] },
  'chevron-right': { duration: 600, keyframes: [
    { transform: 'translateX(0)' }, { transform: 'translateX(2.5px)' }, { transform: 'translateX(0)' }
  ] },
  'chevron-left': { duration: 600, keyframes: [
    { transform: 'translateX(0)' }, { transform: 'translateX(-2.5px)' }, { transform: 'translateX(0)' }
  ] },
  'chevron-down': { duration: 600, keyframes: [
    { transform: 'translateY(0)' }, { transform: 'translateY(2px)' }, { transform: 'translateY(0)' }
  ] },
  moon: { duration: 720, keyframes: [
    { transform: 'rotate(0deg)' }, { transform: 'rotate(-12deg) scale(1.06)' }, { transform: 'rotate(0deg) scale(1)' }
  ] },
  sun: { duration: 760, keyframes: [
    { transform: 'rotate(0deg) scale(1)' }, { transform: 'rotate(45deg) scale(1.08)' }, { transform: 'rotate(0deg) scale(1)' }
  ] },
  waves: { duration: 760, keyframes: [
    { transform: 'translateX(0)' }, { transform: 'translateX(-2px)' }, { transform: 'translateX(2px)' }, { transform: 'translateX(0)' }
  ] },
  user: { duration: 640, keyframes: [
    { transform: 'scale(1) translateY(0)' }, { transform: 'scale(1.08) translateY(-1px)' }, { transform: 'scale(1) translateY(0)' }
  ] },
  trash: { duration: 600, keyframes: [
    { transform: 'rotate(0deg)' }, { transform: 'rotate(-8deg)' }, { transform: 'rotate(7deg)' }, { transform: 'rotate(0deg)' }
  ] },
  power: { duration: 680, keyframes: [
    { transform: 'scale(1)', opacity: 1 }, { transform: 'scale(1.08)', opacity: 0.75 }, { transform: 'scale(1)', opacity: 1 }
  ] },
  wifi: { duration: 720, keyframes: [
    { transform: 'scale(1)', opacity: 1 }, { transform: 'scale(1.08)', opacity: 0.72 }, { transform: 'scale(1)', opacity: 1 }
  ] },
  card: { duration: 640, keyframes: [
    { transform: 'translateY(0) rotate(0deg)' }, { transform: 'translateY(-2px) rotate(-2deg)' }, { transform: 'translateY(0) rotate(0deg)' }
  ] }
};

export function buildAnimatedIconMarkup(name: string, id: string): string | null {
  const spec = iconSpecFor(name);
  return spec ? spec(id) : null;
}

export function iconMotionFor(name: string): { duration: number; easing?: string; keyframes: Keyframe[] } | undefined {
  return ICON_MOTIONS[name];
}

/* ------------------------------------------------------------------ */
/* Runtime: трассировка контура, активная заливка, живые иконки        */
/* ------------------------------------------------------------------ */

type IconAnimState = {
  raf: number;
  anims: Animation[];
  holdTimer: number | null;
  popTimer: number | null;
};

const animStates = new WeakMap<SVGSVGElement, IconAnimState>();

function stateOf(svg: SVGSVGElement): IconAnimState {
  let state = animStates.get(svg);
  if (!state) {
    state = { raf: 0, anims: [], holdTimer: null, popTimer: null };
    animStates.set(svg, state);
  }
  return state;
}

function prefersReducedMotion(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  );
}

function traceEase(t: number): number {
  let u = t;
  for (let i = 0; i < 6; i++) {
    const x = ((1.9 * u - 2.85) * u + 1.95) * u - t;
    const dx = (5.7 * u - 5.7) * u + 1.95;
    if (Math.abs(x) < 1e-5 || !dx) break;
    u -= x / dx;
  }
  u = Math.max(0, Math.min(1, u));
  return u * u * (3 - 2 * u);
}

export function stopIconTrace(svg: SVGSVGElement | null): void {
  if (!svg) return;
  const state = stateOf(svg);
  if (state.raf) {
    cancelAnimationFrame(state.raf);
    state.raf = 0;
  }
  for (const anim of state.anims) {
    try {
      anim.cancel();
    } catch {
      // ignore
    }
  }
  state.anims = [];
  const tip = svg.querySelector<SVGElement>('.ni-tip');
  if (tip) tip.style.opacity = '0';
}

export function runIconTrace(svg: SVGSVGElement | null): void {
  if (!svg || prefersReducedMotion() || typeof svg.animate !== 'function') return;
  const strokes = Array.from(svg.querySelectorAll<SVGElement>('.ni-stroke'));
  if (!strokes.length) return;
  stopIconTrace(svg);
  const state = stateOf(svg);
  const anims: Animation[] = [];
  strokes.forEach((stroke, index) => {
    if (typeof stroke.animate !== 'function') return;
    try {
      anims.push(
        stroke.animate([{ strokeDashoffset: 1 }, { strokeDashoffset: 0 }], {
          duration: TRACE_DURATION,
          delay: index * TRACE_STAGGER,
          easing: 'cubic-bezier(0.65, 0, 0.35, 1)',
          fill: 'backwards',
        }),
      );
    } catch {
      // ignore
    }
  });
  const name = svg.getAttribute('data-anim-icon') ?? '';
  const motion = iconMotionFor(name) ?? {
    duration: TRACE_DURATION,
    easing: 'ease-out',
    keyframes: [{ transform: 'rotate(-6deg)' }, { transform: 'rotate(0deg)' }],
  };
  try {
    anims.push(
      svg.animate(motion.keyframes, {
        duration: motion.duration || TRACE_DURATION,
        easing: motion.easing || 'ease-out',
      }),
    );
  } catch {
    // ignore
  }
  state.anims = anims;

  const tip = svg.querySelector<SVGCircleElement>('.ni-tip');
  const first = strokes[0] as SVGGeometryElement | undefined;
  if (!tip || !first || typeof first.getTotalLength !== 'function' || typeof first.getPointAtLength !== 'function') {
    if (tip) tip.style.opacity = '0';
    return;
  }
  let length = 0;
  try {
    length = first.getTotalLength();
  } catch {
    length = 0;
  }
  if (!length) {
    tip.style.opacity = '0';
    return;
  }
  const start = performance.now();
  tip.style.opacity = '0';
  const step = (now: number) => {
    const t = Math.min(1, (now - start) / TRACE_DURATION);
    try {
      const point = first.getPointAtLength(traceEase(t) * length);
      tip.setAttribute('cx', String(point.x));
      tip.setAttribute('cy', String(point.y));
    } catch {
      // ignore
    }
    tip.style.opacity = String(t < 0.08 ? t / 0.08 : t > 0.85 ? Math.max(0, (1 - t) / 0.15) : 1);
    if (t < 1) {
      state.raf = requestAnimationFrame(step);
    } else {
      tip.style.opacity = '0';
      state.raf = 0;
    }
  };
  state.raf = requestAnimationFrame(step);
}

function startIconHold(svg: SVGSVGElement, trace: boolean): void {
  if (!svg || prefersReducedMotion()) return;
  const count = svg.querySelectorAll('.ni-stroke').length;
  const total = TRACE_DURATION + count * TRACE_STAGGER;
  const state = stateOf(svg);
  svg.setAttribute('data-hold', '1');
  svg.style.setProperty('--ni-delay', '0s');
  if (trace) runIconTrace(svg);
  if (state.holdTimer !== null) window.clearTimeout(state.holdTimer);
  state.holdTimer = window.setTimeout(() => {
    state.holdTimer = null;
    svg.removeAttribute('data-hold');
  }, total);
}

export function isIconHostActive(host: Element | null): boolean {
  if (!host) return false;
  return (
    host.getAttribute('aria-current') === 'page' ||
    host.getAttribute('aria-selected') === 'true' ||
    host.getAttribute('aria-pressed') === 'true' ||
    host.getAttribute('aria-expanded') === 'true' ||
    host.classList.contains('is-active') ||
    host.classList.contains('is-selected')
  );
}

export function syncIconActive(svg: SVGSVGElement | null, active: boolean, animate: boolean): void {
  if (!svg) return;
  const state = stateOf(svg);
  const was = svg.classList.contains('is-active');
  if (active) {
    if (!was) {
      if (animate && !prefersReducedMotion()) {
        startIconHold(svg, true);
        svg.classList.add('is-active');
        svg.classList.remove('is-activated');
        void svg.getBoundingClientRect();
        svg.classList.add('is-activated');
        if (state.popTimer !== null) window.clearTimeout(state.popTimer);
        state.popTimer = window.setTimeout(() => {
          svg.classList.remove('is-activated');
          state.popTimer = null;
        }, 540);
      } else {
        svg.classList.add('is-active');
        svg.removeAttribute('data-hold');
      }
    }
  } else if (was || svg.hasAttribute('data-hold')) {
    svg.classList.remove('is-active', 'is-activated');
    if (state.holdTimer !== null) {
      window.clearTimeout(state.holdTimer);
      state.holdTimer = null;
    }
    if (state.popTimer !== null) {
      window.clearTimeout(state.popTimer);
      state.popTimer = null;
    }
    svg.removeAttribute('data-hold');
    svg.style.setProperty('--ni-delay', '0s');
    stopIconTrace(svg);
  }
}

function iconTriggerFor(svg: SVGSVGElement): Element {
  const button = svg.closest('button, a, label, [role="button"]');
  if (button) return button;
  const keySlot = svg.closest('.lk-key-card__icon, .tma-row__icon');
  if (keySlot) return keySlot.closest('.lk-key-card, .tma-row') ?? keySlot;
  const tile = svg.closest(
    '.lk-hero__meta-item, .tma-hero__why, .tma-hero__stats, .lk-hero__badges, .tma-hero__top',
  );
  if (tile) return tile;
  return svg;
}

export function markLiveIcon(svg: SVGSVGElement): void {
  const selector = '.lk-hero .icon, .tma-hero .icon, .lk-key-card__icon .icon, .tma-row__icon .icon';
  if (!svg.matches(selector)) return;
  svg.classList.add('av-live-svg');
  if (!svg.style.getPropertyValue('--live-delay')) {
    const all = Array.from(document.querySelectorAll<SVGElement>(selector));
    const index = Math.max(0, all.indexOf(svg));
    svg.style.setProperty('--live-delay', `${((index % 6) * 0.16).toFixed(2)}s`);
  }
}

export function bindIconMotion(svg: SVGSVGElement): () => void {
  const trigger = iconTriggerFor(svg);
  const play = (e: Event) => {
    if (e.type === 'pointerenter') {
      const pe = e as PointerEvent;
      if (pe.pointerType && pe.pointerType !== 'mouse') return;
    }
    runIconTrace(svg);
  };
  trigger.addEventListener('pointerenter', play);
  trigger.addEventListener('focusin', play);
  trigger.addEventListener('click', play);
  const onPointerDown = (e: Event) => {
    const pe = e as PointerEvent;
    if (pe.pointerType && pe.pointerType !== 'mouse') runIconTrace(svg);
  };
  if (trigger === svg) svg.addEventListener('pointerdown', onPointerDown);
  return () => {
    trigger.removeEventListener('pointerenter', play);
    trigger.removeEventListener('focusin', play);
    trigger.removeEventListener('click', play);
    if (trigger === svg) svg.removeEventListener('pointerdown', onPointerDown);
  };
}
