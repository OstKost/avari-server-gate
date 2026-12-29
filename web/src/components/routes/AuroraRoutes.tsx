import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from 'react';
import type { AvailabilityResponse } from '../../api/types';
import { CountryFlag, countryName } from '../../ds/ui';
import { formatDateTime } from '../../lib/format';
import { isUsableHealth } from '../../lib/diagnostics';
import { isPageActiveNow, watchPageActivity } from '../../hooks/usePageActive';
import markUrl from '../../ds/assets/avari-mark.svg';
import './aurora.css';

export type AuroraUser = 'computer' | 'phone';
export type AuroraHealth = 'healthy' | 'degraded' | 'unhealthy' | 'unknown';

export interface AuroraNodeView {
  id: string;
  name: string;
  country: string;
  health: AuroraHealth;
  lastChecked: string | null;
}

export interface AuroraExitView extends AuroraNodeView {
  active: boolean;
  egress: AuroraHealth;
}

export interface AuroraModel {
  loaded: boolean;
  generatedAt: string | null;
  entry: AuroraNodeView | null;
  exits: AuroraExitView[];
  activeExit: AuroraExitView | null;
  gateKnown: boolean;
  cascadeAvailable: boolean;
  cascadeDegraded: boolean;
  cascadeReason: string | null;
  splitEnabled: boolean;
  directNodes: AuroraNodeView[];
  healthyDirect: number;
}

interface AuroraStage {
  node: string;
  pref?: 'bottom';
  tone?: 'direct' | 'cascade';
  text: string;
}

const EMPTY_MODEL: AuroraModel = {
  loaded: false,
  generatedAt: null,
  entry: null,
  exits: [],
  activeExit: null,
  gateKnown: false,
  cascadeAvailable: false,
  cascadeDegraded: false,
  cascadeReason: null,
  splitEnabled: true,
  directNodes: [],
  healthyDirect: 0,
};

/** Собирает клиентскую модель Aurora из /v1/availability (или публичного /v1/public/topology). */
export function buildAuroraModel(availability: AvailabilityResponse | null): AuroraModel {
  if (!availability) return EMPTY_MODEL;
  const pa = availability.protocols.find((p) => p.protocol === 'awg') ?? availability.protocols[0] ?? null;
  if (!pa) return { ...EMPTY_MODEL, loaded: true, generatedAt: availability.generated_at };
  const cascade = pa.cascade ?? null;

  const entries = cascade?.entry_nodes ?? [];
  const entryRaw = entries.find((n) => n.health === 'healthy') ?? entries.find((n) => n.health === 'degraded') ?? entries[0] ?? null;
  const entry: AuroraNodeView | null = entryRaw
    ? {
        id: entryRaw.node_id,
        name: entryRaw.display_name,
        country: entryRaw.country,
        health: entryRaw.health,
        lastChecked: entryRaw.last_checked ?? null,
      }
    : null;

  const gateKnown = cascade?.gate_state === 'known';
  const activeExitId = gateKnown ? (cascade?.active_exit?.node_id ?? null) : null;
  const activeFlagFallback = new Set(
    gateKnown ? (cascade?.exit_pool?.exits ?? []).filter((x) => x.active).map((x) => x.node_id) : [],
  );
  const exits: AuroraExitView[] = (cascade?.exit_pool?.exits ?? [])
    .map((x) => ({
      id: x.node_id,
      name: x.display_name,
      country: x.country,
      health: x.node_health,
      egress: x.egress_health,
      active: gateKnown && (x.node_id === activeExitId || activeFlagFallback.has(x.node_id)),
      lastChecked: x.last_checked ?? null,
    }))
    .sort((a, b) => {
      if (a.active !== b.active) return a.active ? -1 : 1;
      if (a.health !== b.health) return healthRank(a.health) - healthRank(b.health);
      return 0;
    });
  const activeExit = exits.find((x) => x.active) ?? null;

  const directMap = new Map<string, AuroraNodeView>();
  for (const n of pa.direct.nodes ?? []) {
    if (directMap.has(n.node_id)) continue;
    directMap.set(n.node_id, {
      id: n.node_id,
      name: n.display_name,
      country: n.country,
      health: n.health,
      lastChecked: n.last_checked ?? null,
    });
  }
  const directNodes = Array.from(directMap.values());
  const healthyDirect = directNodes.filter((n) => isUsableHealth(n.health)).length;

  return {
    loaded: true,
    generatedAt: availability.generated_at,
    entry,
    exits,
    activeExit,
    gateKnown,
    cascadeAvailable: cascade?.available ?? false,
    cascadeDegraded: cascade?.degraded ?? false,
    cascadeReason: cascade?.reason?.code ?? null,
    splitEnabled: cascade?.split_enabled ?? true,
    directNodes,
    healthyDirect,
  };
}

function healthRank(health: AuroraHealth): number {
  return health === 'healthy' ? 0 : health === 'degraded' ? 1 : health === 'unknown' ? 2 : 3;
}

function healthTone(health: AuroraHealth): 'ok' | 'warn' | 'bad' | 'unk' {
  return health === 'healthy' ? 'ok' : health === 'degraded' ? 'warn' : health === 'unhealthy' ? 'bad' : 'unk';
}

function healthWord(health: AuroraHealth): string {
  return health === 'healthy'
    ? 'Доступен'
    : health === 'degraded'
      ? 'Частично доступен'
      : health === 'unhealthy'
        ? 'Недоступен'
        : 'Неизвестно';
}

function healthNodeClass(health: AuroraHealth): string {
  return health === 'unhealthy' ? ' is-bad' : health === 'degraded' ? ' is-warn' : health === 'unknown' ? ' is-unk' : '';
}

interface AuroraServerTip {
  key: string;
  name: string;
  country: string;
  role: string;
  health: AuroraHealth;
  lastChecked: string | null;
}

function serverTipStatus(health: AuroraHealth): string {
  return health === 'healthy'
    ? 'Доступен'
    : health === 'degraded'
      ? 'Частично доступен'
      : health === 'unhealthy'
        ? 'Недоступен'
        : 'Проверка';
}

function prefersReducedMotion(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  );
}

/* ------------------------------------------------------------------ */
/* Geometry                                                           */
/* ------------------------------------------------------------------ */

type Side = 'left' | 'right' | 'top' | 'bottom';
type EdgeRoute = 'bezier' | 'mobile-direct' | 'mobile-branch';
type EdgeKind = 'user-computer' | 'user-phone' | 'direct' | 'cascade' | 'exit';

interface EdgeSpec {
  id: string;
  from: string;
  to: string;
  fs: Side;
  ff: number;
  ts: Side;
  tf: number;
  route: EdgeRoute;
  railPosition?: number;
  kind: EdgeKind;
}

interface Point {
  x: number;
  y: number;
}

interface FlowTip {
  el: HTMLDivElement;
  node: string;
  pref: 'top' | 'bottom';
}

interface EdgeRuntime {
  spec: EdgeSpec;
  index: number;
  path: SVGPathElement;
  pstart: SVGCircleElement;
  pend: SVGCircleElement;
  circles: SVGCircleElement[];
  active: boolean;
  mode: 'idle' | 'active' | 'draining';
  dots: Array<{ p: number }>;
  activeColor: string;
  length: number;
}

interface FlowState {
  scene: HTMLDivElement;
  svg: SVGSVGElement;
  edges: EdgeRuntime[];
  tips: FlowTip[];
  raf: number;
  last: number;
  canAnimate: boolean;
  compact: boolean;
}

function num(v: number): number {
  return Math.round(v * 100) / 100;
}

function bezierD(p1: Point, p2: Point, fromSide: Side): string {
  const start = `M ${num(p1.x)} ${num(p1.y)}`;
  const end = `${num(p2.x)} ${num(p2.y)}`;
  if (fromSide === 'top' || fromSide === 'bottom') {
    const bend = (p2.y - p1.y) * 0.42;
    return `${start} C ${num(p1.x)} ${num(p1.y + bend)}, ${num(p2.x)} ${num(p2.y - bend)}, ${end}`;
  }
  const bend = (p2.x - p1.x) * 0.42;
  return `${start} C ${num(p1.x + bend)} ${num(p1.y)}, ${num(p2.x - bend)} ${num(p2.y)}, ${end}`;
}

function roundedPolyline(pts: Point[], radius: number): string {
  if (pts.length < 2) return '';
  let d = `M ${num(pts[0].x)} ${num(pts[0].y)}`;
  for (let i = 1; i < pts.length - 1; i++) {
    const prev = pts[i - 1];
    const cur = pts[i];
    const next = pts[i + 1];
    const v1x = cur.x - prev.x;
    const v1y = cur.y - prev.y;
    const v2x = next.x - cur.x;
    const v2y = next.y - cur.y;
    const l1 = Math.hypot(v1x, v1y);
    const l2 = Math.hypot(v2x, v2y);
    if (l1 < 0.5) continue;
    if (l2 < 0.5) {
      d += ` L ${num(cur.x)} ${num(cur.y)}`;
      continue;
    }
    const rr = Math.min(radius, l1 / 2, l2 / 2);
    const ax = cur.x - (v1x / l1) * rr;
    const ay = cur.y - (v1y / l1) * rr;
    const bx = cur.x + (v2x / l2) * rr;
    const by = cur.y + (v2y / l2) * rr;
    d += ` L ${num(ax)} ${num(ay)} Q ${num(cur.x)} ${num(cur.y)} ${num(bx)} ${num(by)}`;
  }
  const last = pts[pts.length - 1];
  d += ` L ${num(last.x)} ${num(last.y)}`;
  return d;
}

function anchor(el: Element, scene: Element, side: Side, frac: number): Point {
  const r = el.getBoundingClientRect();
  const c = scene.getBoundingClientRect();
  const x = r.left - c.left;
  const y = r.top - c.top;
  const w = r.width;
  const h = r.height;
  if (side === 'left') return { x, y: y + h * frac };
  if (side === 'right') return { x: x + w, y: y + h * frac };
  if (side === 'top') return { x: x + w * frac, y };
  return { x: x + w * frac, y: y + h };
}

function buildEdgeSpecs(model: AuroraModel, compact: boolean): EdgeSpec[] {
  const specs: EdgeSpec[] = [
    { id: 'computer-app', from: 'user-computer', to: 'app', fs: 'bottom', ff: 0.5, ts: 'top', tf: 0.3, route: 'bezier', kind: 'user-computer' },
    { id: 'phone-app', from: 'user-phone', to: 'app', fs: 'bottom', ff: 0.5, ts: 'top', tf: 0.7, route: 'bezier', kind: 'user-phone' },
  ];

  const direct = model.directNodes;
  direct.forEach((node, i) => {
    const n = direct.length;
    if (compact) {
      const position = n > 1 ? i / (n - 1) : 0.5;
      specs.push({
        id: `app-direct-${node.id}`,
        from: 'app',
        to: `direct-${node.id}`,
        fs: 'left',
        ff: 0.84 - 0.64 * position,
        railPosition: position,
        ts: 'left',
        tf: 0.5,
        route: 'mobile-direct',
        kind: 'direct',
      });
    } else {
      const frac = n > 1 ? 0.12 + 0.76 * (i / (n - 1)) : 0.5;
      specs.push({
        id: `app-direct-${node.id}`,
        from: 'app',
        to: `direct-${node.id}`,
        fs: 'left',
        ff: frac,
        ts: 'right',
        tf: 0.5,
        route: 'bezier',
        kind: 'direct',
      });
    }
  });

  specs.push(
    compact
      ? { id: 'app-cascade', from: 'app', to: 'cascade', fs: 'bottom', ff: 0.72, ts: 'top', tf: 0.5, route: 'bezier', kind: 'cascade' }
      : { id: 'app-cascade', from: 'app', to: 'cascade', fs: 'right', ff: 0.5, ts: 'left', tf: 0.5, route: 'bezier', kind: 'cascade' },
  );

  const branches = [...model.exits.map((x) => ({ key: `exit-${x.id}`, id: `cascade-exit-${x.id}` })), { key: 'runet', id: 'cascade-runet' }];
  branches.forEach((branch, i) => {
    const n = branches.length;
    if (compact) {
      const position = n > 1 ? i / (n - 1) : 0.5;
      specs.push({
        id: branch.id,
        from: 'cascade',
        to: branch.key,
        fs: 'right',
        ff: 0.84 - 0.64 * position,
        railPosition: position,
        ts: 'right',
        tf: 0.5,
        route: 'mobile-branch',
        kind: 'exit',
      });
    } else {
      const frac = n > 1 ? 0.14 + 0.72 * (i / (n - 1)) : 0.5;
      specs.push({
        id: branch.id,
        from: 'cascade',
        to: branch.key,
        fs: 'right',
        ff: frac,
        ts: 'left',
        tf: 0.5,
        route: 'bezier',
        kind: 'exit',
      });
    }
  });

  return specs;
}

/* ------------------------------------------------------------------ */
/* Dots animation (undertone-clone logic)                             */
/* ------------------------------------------------------------------ */

const ACTIVE_OFFSETS = [0, 0.25, 0.5, 0.75];
const IDLE_OFFSETS = [0.5];
const ACTIVE_DUR = 2.4;
const IDLE_DUR = 4.2;
const MAX_DOTS = ACTIVE_OFFSETS.length;

function seedDots(offsets: number[], dur: number, index: number): Array<{ p: number }> {
  return offsets.map((offset) => ({ p: (offset + (index * 0.35) / dur) % 1 }));
}

function nodeEl(scene: Element, key: string): HTMLElement | null {
  return scene.querySelector<HTMLElement>(`[data-ak-node="${key}"]`);
}

function createEdges(svg: SVGSVGElement, specs: EdgeSpec[]): EdgeRuntime[] {
  const S = 'http://www.w3.org/2000/svg';
  while (svg.firstChild) svg.removeChild(svg.firstChild);
  return specs.map((spec, index) => {
    const g = document.createElementNS(S, 'g');
    g.setAttribute('class', 'ak-edge-group');
    g.setAttribute('data-edge', spec.id);
    const path = document.createElementNS(S, 'path');
    path.setAttribute('class', 'ak-flow-path');
    g.appendChild(path);
    const pstart = document.createElementNS(S, 'circle');
    pstart.setAttribute('r', '2.4');
    pstart.setAttribute('class', 'ak-port');
    g.appendChild(pstart);
    const pend = document.createElementNS(S, 'circle');
    pend.setAttribute('r', '2.4');
    pend.setAttribute('class', 'ak-port');
    g.appendChild(pend);
    const circles: SVGCircleElement[] = [];
    for (let i = 0; i < MAX_DOTS; i++) {
      const c = document.createElementNS(S, 'circle');
      c.setAttribute('r', '0');
      c.setAttribute('opacity', '0');
      g.appendChild(c);
      circles.push(c);
    }
    svg.appendChild(g);
    return {
      spec,
      index,
      path,
      pstart,
      pend,
      circles,
      active: false,
      mode: 'idle',
      dots: seedDots(IDLE_OFFSETS, IDLE_DUR, index),
      activeColor: spec.kind === 'direct' || spec.kind === 'user-computer' ? '#f3d08d' : '#7cc4ff',
      length: 0,
    };
  });
}

function measurePathLength(edge: EdgeRuntime): number {
  const path = edge.path as SVGPathElement & { getTotalLength?: () => number };
  if (typeof path.getTotalLength !== 'function') return 0;
  try {
    edge.length = path.getTotalLength();
  } catch {
    edge.length = 0;
  }
  return edge.length;
}

function positionStaticDots(edge: EdgeRuntime): void {
  edge.circles.forEach((c) => c.setAttribute('opacity', '0'));
  const path = edge.path as SVGPathElement & { getTotalLength?: () => number; getPointAtLength?: (d: number) => DOMPoint };
  if (typeof path.getPointAtLength !== 'function') return;
  const len = edge.length || measurePathLength(edge);
  if (!len) return;
  const offsets = edge.active ? [0.18, 0.5, 0.82] : [0.5];
  offsets.forEach((off, i) => {
    const c = edge.circles[i];
    if (!c) return;
    try {
      const pt = path.getPointAtLength(len * off);
      c.setAttribute('cx', pt.x.toFixed(2));
      c.setAttribute('cy', pt.y.toFixed(2));
      c.setAttribute('r', edge.active ? '3.4' : '2');
      c.setAttribute('fill', edge.active ? edge.activeColor : '#92cdff');
      c.setAttribute('opacity', edge.active ? '1' : '0.6');
    } catch {
      // ignore
    }
  });
}

function layoutEdges(flow: FlowState): void {
  const sceneRect = flow.scene.getBoundingClientRect();
  const w = Math.max(1, sceneRect.width);
  const h = Math.max(1, sceneRect.height);
  flow.svg.setAttribute('width', String(w));
  flow.svg.setAttribute('height', String(h));
  flow.svg.setAttribute('viewBox', `0 0 ${w} ${h}`);

  flow.edges.forEach((edge) => {
    const fromEl = nodeEl(flow.scene, edge.spec.from);
    const toEl = nodeEl(flow.scene, edge.spec.to);
    if (!fromEl || !toEl) return;
    const p1 = anchor(fromEl, flow.scene, edge.spec.fs, edge.spec.ff);
    const p2 = anchor(toEl, flow.scene, edge.spec.ts, edge.spec.tf);
    let d: string;
    if (edge.spec.route === 'mobile-direct') {
      // Near destinations use the inner lanes; farther destinations bend outside them.
      const rail = 18 - 12 * (edge.spec.railPosition ?? 0.5);
      d = roundedPolyline([p1, { x: rail, y: p1.y }, { x: rail, y: p2.y }, p2], 8);
    } else if (edge.spec.route === 'mobile-branch') {
      const rail = w - 18 + 12 * (edge.spec.railPosition ?? 0.5);
      d = roundedPolyline([p1, { x: rail, y: p1.y }, { x: rail, y: p2.y }, p2], 8);
    } else {
      d = bezierD(p1, p2, edge.spec.fs);
    }
    edge.path.setAttribute('d', d);
    measurePathLength(edge);
    edge.pstart.setAttribute('cx', String(num(p1.x)));
    edge.pstart.setAttribute('cy', String(num(p1.y)));
    edge.pend.setAttribute('cx', String(num(p2.x)));
    edge.pend.setAttribute('cy', String(num(p2.y)));
    if (!flow.canAnimate) positionStaticDots(edge);
  });
  positionTips(flow);
}

function setEdgeActive(edge: EdgeRuntime, active: boolean): void {
  if (edge.active === active) return;
  edge.active = active;
  edge.path.classList.toggle('is-active', active);
  edge.pstart.classList.toggle('is-active', active);
  edge.pend.classList.toggle('is-active', active);
  if (active) {
    edge.path.style.stroke = edge.activeColor;
    edge.pstart.style.fill = edge.activeColor;
    edge.pend.style.fill = edge.activeColor;
    edge.mode = 'active';
    edge.dots = seedDots(ACTIVE_OFFSETS, ACTIVE_DUR, edge.index);
  } else {
    edge.path.style.stroke = '';
    edge.pstart.style.fill = '';
    edge.pend.style.fill = '';
    if (edge.mode === 'active' || edge.mode === 'draining') {
      edge.mode = edge.dots.length ? 'draining' : 'idle';
      if (edge.mode === 'idle') edge.dots = seedDots(IDLE_OFFSETS, IDLE_DUR, edge.index);
    }
  }
}

function tickFlow(flow: FlowState, now: number): void {
  const dt = Math.min((now - flow.last) / 1000, 0.05);
  flow.last = now;
  flow.edges.forEach((edge) => {
    if (edge.mode === 'draining') {
      edge.dots.forEach((d) => {
        d.p += dt / ACTIVE_DUR;
      });
      edge.dots = edge.dots.filter((d) => d.p < 1);
      if (edge.dots.length === 0) {
        edge.mode = 'idle';
        edge.dots = seedDots(IDLE_OFFSETS, IDLE_DUR, edge.index);
      }
    } else {
      const dur = edge.mode === 'active' ? ACTIVE_DUR : IDLE_DUR;
      edge.dots.forEach((d) => {
        d.p += dt / dur;
        if (d.p >= 1) d.p -= 1;
      });
    }
    const path = edge.path as SVGPathElement & { getPointAtLength?: (d: number) => DOMPoint };
    if (typeof path.getPointAtLength !== 'function') return;
    const len = edge.length || measurePathLength(edge);
    if (!len) return;
    const dense = edge.mode !== 'idle';
    edge.circles.forEach((c, i) => {
      const dot = edge.dots[i];
      if (!dot) {
        c.setAttribute('opacity', '0');
        return;
      }
      try {
        const pt = path.getPointAtLength(dot.p * len);
        c.setAttribute('cx', pt.x.toFixed(2));
        c.setAttribute('cy', pt.y.toFixed(2));
        c.setAttribute('r', dense ? '4.3' : '2.1');
        c.setAttribute('fill', dense ? edge.activeColor : '#92cdff');
        c.setAttribute('opacity', dense ? '1' : '0.62');
      } catch {
        // ignore
      }
    });
  });
}

function positionTips(flow: FlowState): void {
  if (!flow.tips.length) return;
  const sr = flow.scene.getBoundingClientRect();
  const sw = sr.width;
  const sh = sr.height;
  flow.tips.forEach((tip) => {
    const node = nodeEl(flow.scene, tip.node);
    const el = tip.el;
    if (!node || !el) return;
    const nr = node.getBoundingClientRect();
    const nL = nr.left - sr.left;
    const nT = nr.top - sr.top;
    const nB = nT + nr.height;
    const tw = el.offsetWidth;
    const th = el.offsetHeight;
    if (!tw || !th) return;
    let left = nL + (nr.width - tw) / 2;
    left = Math.max(8, Math.min(sw - tw - 8, left));
    const gap = 10;
    const topPos = nT - th - gap;
    const bottomPos = nB + gap;
    let top: number;
    let placement: 'top' | 'bottom';
    if (tip.pref === 'bottom') {
      if (bottomPos + th <= sh - 6) {
        placement = 'bottom';
        top = bottomPos;
      } else if (topPos >= 6) {
        placement = 'top';
        top = topPos;
      } else {
        placement = 'bottom';
        top = Math.max(6, Math.min(sh - th - 6, bottomPos));
      }
    } else if (topPos >= 6) {
      placement = 'top';
      top = topPos;
    } else if (bottomPos + th <= sh - 6) {
      placement = 'bottom';
      top = bottomPos;
    } else {
      placement = 'top';
      top = Math.max(6, Math.min(sh - th - 6, topPos));
    }
    el.style.left = `${left.toFixed(1)}px`;
    el.style.top = `${top.toFixed(1)}px`;
    el.dataset.placement = placement;
    const arrow = Math.max(14, Math.min(tw - 14, nL + nr.width / 2 - left));
    el.style.setProperty('--ak-arrow-x', `${arrow.toFixed(1)}px`);
  });
}

/* ------------------------------------------------------------------ */
/* Route & stages                                                     */
/* ------------------------------------------------------------------ */

interface ActiveRoute {
  edgeIds: Set<string>;
  nodeIds: Set<string>;
  picked: string | null;
}

function computeRoute(model: AuroraModel, activeUser: AuroraUser | null, targetDirect: AuroraNodeView | null): ActiveRoute {
  const edgeIds = new Set<string>();
  const nodeIds = new Set<string>();
  let picked: string | null = null;
  if (activeUser === 'computer') {
    nodeIds.add('user-computer');
    nodeIds.add('app');
    edgeIds.add('computer-app');
    if (targetDirect) {
      nodeIds.add(`direct-${targetDirect.id}`);
      picked = `direct-${targetDirect.id}`;
      edgeIds.add(`app-direct-${targetDirect.id}`);
    }
  } else if (activeUser === 'phone') {
    nodeIds.add('user-phone');
    nodeIds.add('app');
    edgeIds.add('phone-app');
    if (model.entry && isUsableHealth(model.entry.health)) {
      nodeIds.add('cascade');
      picked = 'cascade';
      edgeIds.add('app-cascade');
      nodeIds.add('runet');
      edgeIds.add('cascade-runet');
      if (model.gateKnown && model.activeExit && model.cascadeAvailable) {
        nodeIds.add(`exit-${model.activeExit.id}`);
        edgeIds.add(`cascade-exit-${model.activeExit.id}`);
      }
    }
  }
  return { edgeIds, nodeIds, picked };
}

function buildStages(model: AuroraModel, activeUser: AuroraUser | null, targetDirect: AuroraNodeView | null): AuroraStage[] {
  const stages: AuroraStage[] = [];
  if (activeUser === 'computer') {
    stages.push({ node: 'user-computer', tone: 'direct', text: 'Компьютер отправляет трафик по прямому профилю.' });
    stages.push({
      node: 'app',
      pref: 'bottom',
      tone: 'direct',
      text: 'AvariKeys выдаёт конфиг и проверяет доступность выбранного сервера.',
    });
    if (targetDirect) {
      stages.push({
        node: `direct-${targetDirect.id}`,
        tone: 'direct',
        text: `${targetDirect.name} выпускает трафик в интернет напрямую, минуя каскад.`,
      });
    }
  } else if (activeUser === 'phone') {
    stages.push({ node: 'user-phone', text: 'Телефон подключается по каскадному профилю.' });
    stages.push({ node: 'app', pref: 'bottom', text: 'AvariKeys ведёт по маршруту и следит за доступностью.' });
    if (model.entry && isUsableHealth(model.entry.health)) {
      if (!model.gateKnown) {
        stages.push({ node: 'cascade', text: 'Каскадный сервер принял трафик, но Gate недоступен — активный выход неизвестен.' });
      } else if (!model.cascadeAvailable) {
        stages.push({
          node: 'cascade',
          text: `Каскадный сервер доступен, но каскад не работает (${model.cascadeReason ?? 'нет здорового выхода'}).`,
        });
      } else {
        stages.push({ node: 'cascade', text: 'Каскадный сервер принимает трафик и передаёт его дальше по маршруту.' });
      }
      stages.push({
        node: 'runet',
        pref: 'bottom',
        text: model.splitEnabled
          ? 'РуНет: российские сайты идут напрямую в интернет РФ (split).'
          : 'РуНет: выход в интернет РФ через каскадный сервер.',
      });
    }
    if (model.entry && isUsableHealth(model.entry.health) && model.gateKnown && model.activeExit && model.cascadeAvailable) {
      stages.push({ node: `exit-${model.activeExit.id}`, text: `${model.activeExit.name} выпускает трафик в интернет за пределами РФ.` });
    }
  }
  return stages;
}

function clearTips(flow: FlowState): void {
  const layer = flow.scene.querySelector<HTMLElement>('.ak-tip-layer');
  if (layer) {
    while (layer.firstChild) layer.removeChild(layer.firstChild);
  }
  flow.tips = [];
}

function renderDesktopTips(flow: FlowState, stages: AuroraStage[]): void {
  clearTips(flow);
  if (flow.compact || stages.length === 0) return;
  const layer = flow.scene.querySelector<HTMLElement>('.ak-tip-layer');
  if (!layer) return;
  stages.forEach((stage) => {
    const node = nodeEl(flow.scene, stage.node);
    if (!node) return;
    const el = document.createElement('div');
    el.className = 'ak-tip';
    el.dataset.tone = stage.tone ?? 'cascade';
    el.dataset.placement = 'top';
    el.textContent = stage.text;
    layer.appendChild(el);
    flow.tips.push({ el, node: stage.node, pref: stage.pref ?? 'top' });
  });
  positionTips(flow);
  flow.tips.forEach((t) => t.el.classList.add('is-visible'));
}

/* ------------------------------------------------------------------ */
/* Backdrop                                                           */
/* ------------------------------------------------------------------ */

function makeStars(count: number, seedBase: number, maxR: number, opacityMax: number) {
  const out = [];
  for (let i = 0; i < count; i++) {
    const k = i + seedBase * 37;
    const seed = (k * 9301 + 49297) % 233280;
    const x = (seed / 233280) * 1000;
    const y = (((k * 4241 + 19381) % 233280) / 233280) * 460;
    const r = 0.5 + ((k * 7) % 10) * 0.11 * maxR;
    const o = (0.14 + ((k * 13) % 10) * 0.04) * opacityMax;
    out.push(
      <circle
        key={`${seedBase}-${i}`}
        cx={x.toFixed(1)}
        cy={y.toFixed(1)}
        r={r.toFixed(2)}
        fill={i % 4 === 0 ? '#ffffff' : '#9fd0ff'}
        opacity={o.toFixed(2)}
      />,
    );
  }
  return out;
}

/* ------------------------------------------------------------------ */
/* Component                                                          */
/* ------------------------------------------------------------------ */

export function AuroraRoutes({
  availability,
  surface = 'app',
  compact: forceCompact = false,
  error = false,
}: {
  availability: AvailabilityResponse | null;
  surface?: 'landing' | 'app' | 'tma';
  compact?: boolean;
  error?: boolean;
}) {
  const model = useMemo(() => buildAuroraModel(availability), [availability]);

  const rootRef = useRef<HTMLDivElement>(null);
  const sceneRef = useRef<HTMLDivElement>(null);
  const svgRef = useRef<SVGSVGElement>(null);
  const flowRef = useRef<FlowState | null>(null);

  const [containerCompact, setContainerCompact] = useState(false);
  const compact = forceCompact || containerCompact;
  const showBackdrop = surface !== 'app';

  const [hover, setHover] = useState<AuroraUser | null>(null);
  const [pinned, setPinned] = useState<AuroraUser | null>(null);
  const [serverTip, setServerTip] = useState<AuroraServerTip | null>(null);
  const [directIndex, setDirectIndex] = useState(-1);
  const [directTargetId, setDirectTargetId] = useState<string | null>(null);

  const activeUser = hover ?? pinned;

  const healthyDirect = useMemo(() => model.directNodes.filter((n) => isUsableHealth(n.health)), [model]);
  const targetDirect = useMemo(() => {
    if (!healthyDirect.length) return null;
    const byId = directTargetId ? healthyDirect.find((n) => n.id === directTargetId) : null;
    if (byId) return byId;
    const idx = directIndex >= 0 ? directIndex % healthyDirect.length : 0;
    return healthyDirect[idx] ?? healthyDirect[0] ?? null;
  }, [healthyDirect, directTargetId, directIndex]);

  const stages = useMemo(() => buildStages(model, activeUser, targetDirect), [model, activeUser, targetDirect]);

  const advanceDirect = useCallback(() => {
    if (!healthyDirect.length) return;
    const next = directIndex < 0 ? 0 : (directIndex + 1) % healthyDirect.length;
    setDirectIndex(next);
    const target = healthyDirect[next];
    if (target) setDirectTargetId(target.id);
  }, [healthyDirect, directIndex]);

  // Measure container to decide between the desktop graph and compact mobile layout.
  useEffect(() => {
    if (forceCompact) {
      setContainerCompact(true);
      return;
    }
    const el = rootRef.current;
    if (!el) return;
    const measure = () => {
      const w = el.clientWidth || (typeof window !== 'undefined' ? window.innerWidth : 1200);
      setContainerCompact(w > 0 && w < 960);
    };
    measure();
    if (typeof ResizeObserver !== 'undefined') {
      const ro = new ResizeObserver(measure);
      ro.observe(el);
      return () => ro.disconnect();
    }
    window.addEventListener('resize', measure);
    return () => window.removeEventListener('resize', measure);
  }, [forceCompact]);

  // Build edges / dots for the current layout.
  useEffect(() => {
    const scene = sceneRef.current;
    const svg = svgRef.current;
    if (!scene || !svg) return;
    const specs = buildEdgeSpecs(model, compact);
    const edges = createEdges(svg, specs);
    const firstPath = edges[0]?.path as (SVGPathElement & { getTotalLength?: () => number }) | undefined;
    const canAnimate = !prefersReducedMotion() && !!firstPath && typeof firstPath.getTotalLength === 'function';
    const flow: FlowState = {
      scene,
      svg,
      edges,
      tips: [],
      raf: 0,
      last: performance.now(),
      canAnimate,
      compact,
    };
    flowRef.current = flow;
    layoutEdges(flow);

    let destroyed = false;
    let inView = typeof IntersectionObserver === 'undefined';
    let pageActive = isPageActiveNow();
    const stop = () => {
      if (flow.raf) cancelAnimationFrame(flow.raf);
      flow.raf = 0;
    };
    const step = (now: number) => {
      flow.raf = 0;
      if (destroyed || flowRef.current !== flow || !inView || !pageActive) return;
      tickFlow(flow, now);
      if (!destroyed && flowRef.current === flow && inView && pageActive) {
        flow.raf = requestAnimationFrame(step);
      }
    };
    const start = () => {
      if (!canAnimate || destroyed || !inView || !pageActive || flow.raf) return;
      flow.last = performance.now();
      flow.raf = requestAnimationFrame(step);
    };

    let intersectionObserver: IntersectionObserver | null = null;
    if (canAnimate && typeof IntersectionObserver !== 'undefined') {
      intersectionObserver = new IntersectionObserver(
        (entries) => {
          const entry = entries[entries.length - 1];
          const next = entry ? entry.isIntersecting : false;
          if (next === inView) return;
          inView = next;
          if (inView) start();
          else stop();
        },
        { threshold: 0 },
      );
      intersectionObserver.observe(scene);
    }
    const unwatchPage = canAnimate
      ? watchPageActivity((active) => {
          pageActive = active;
          if (active) start();
          else stop();
        })
      : null;
    if (canAnimate && typeof IntersectionObserver === 'undefined') start();

    const relayout = () => {
      if (flowRef.current !== flow) return;
      layoutEdges(flow);
    };
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(relayout);
      ro.observe(scene);
    } else {
      window.addEventListener('resize', relayout);
    }

    return () => {
      destroyed = true;
      stop();
      intersectionObserver?.disconnect();
      unwatchPage?.();
      ro?.disconnect();
      if (!ro) window.removeEventListener('resize', relayout);
      while (svg.firstChild) svg.removeChild(svg.firstChild);
      if (flowRef.current === flow) flowRef.current = null;
    };
  }, [model, compact]);

  // Apply the selected route: highlight nodes/edges and show client tooltips.
  useEffect(() => {
    const flow = flowRef.current;
    const scene = sceneRef.current;
    if (!flow || !scene) return;
    const route = computeRoute(model, activeUser, targetDirect);
    scene.querySelectorAll<HTMLElement>('[data-ak-node]').forEach((el) => {
      const id = el.dataset.akNode ?? '';
      el.classList.toggle('is-route', route.nodeIds.has(id));
      el.classList.toggle('is-picked', id === route.picked);
    });
    flow.edges.forEach((edge) => {
      setEdgeActive(edge, route.edgeIds.has(edge.spec.id));
      if (!flow.canAnimate && typeof edge.path.getTotalLength === 'function') {
        positionStaticDots(edge);
      }
    });
    renderDesktopTips(flow, stages);
  }, [model, activeUser, targetDirect, compact, stages]);

  // Parallax background.
  useEffect(() => {
    const scene = sceneRef.current;
    if (!showBackdrop || !scene || prefersReducedMotion()) return;
    const onMove = (e: PointerEvent) => {
      if (e.pointerType === 'touch') return;
      const r = scene.getBoundingClientRect();
      if (!r.width || !r.height) return;
      const nx = ((e.clientX - r.left) / r.width - 0.5) * 2;
      const ny = ((e.clientY - r.top) / r.height - 0.5) * 2;
      scene.style.setProperty('--ak-px', Math.max(-1, Math.min(1, nx)).toFixed(3));
      scene.style.setProperty('--ak-py', Math.max(-1, Math.min(1, ny)).toFixed(3));
    };
    const onLeave = () => {
      scene.style.setProperty('--ak-px', '0');
      scene.style.setProperty('--ak-py', '0');
    };
    scene.addEventListener('pointermove', onMove);
    scene.addEventListener('pointerleave', onLeave);
    return () => {
      scene.removeEventListener('pointermove', onMove);
      scene.removeEventListener('pointerleave', onLeave);
    };
  }, [showBackdrop]);

  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key === 'Escape' && (pinned || hover)) {
        setPinned(null);
        setHover(null);
      }
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [pinned, hover]);

  const onUserEnter = (user: AuroraUser) => {
    if (user === 'computer') advanceDirect();
    setHover(user);
  };
  const onUserLeave = (user: AuroraUser) => {
    setHover((prev) => (prev === user ? null : prev));
  };
  const onUserFocus = (user: AuroraUser) => {
    if (user === 'computer' && !targetDirect) advanceDirect();
    setHover(user);
  };
  const onUserBlur = (user: AuroraUser) => {
    setHover((prev) => (prev === user ? null : prev));
  };
  const onUserClick = (user: AuroraUser, e: MouseEvent<HTMLButtonElement>) => {
    e.stopPropagation();
    if (pinned === user) {
      setPinned(null);
      setHover(null);
      return;
    }
    if (user === 'computer' && hover !== 'computer' && !targetDirect) advanceDirect();
    setPinned(user);
  };
  const onKeyDownUser = (user: AuroraUser, e: KeyboardEvent<HTMLButtonElement>) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      onUserClick(user, e as unknown as MouseEvent<HTMLButtonElement>);
    }
  };
  const onSceneClick = (e: MouseEvent<HTMLDivElement>) => {
    const t = e.target as Element | null;
    if (t?.closest?.('[data-ak-user]')) return;
    if (pinned || hover) {
      setPinned(null);
      setHover(null);
    }
  };

  const generatedLabel = model.generatedAt ? `обновлено ${formatDateTime(model.generatedAt)}` : model.loaded ? 'статус получен' : 'загрузка статуса';

  const entries = model.entry ? [model.entry] : [];
  const directLabel = model.loaded ? `${model.healthyDirect} из ${model.directNodes.length}` : '—';
  const exitsLabel = !model.loaded
    ? '—'
    : !model.gateKnown
      ? 'неизвестно'
      : `${model.exits.filter((x) => isUsableHealth(x.health)).length} из ${model.exits.length}`;
  const cascadeNote = !model.loaded
    ? ''
    : !model.entry || !isUsableHealth(model.entry.health)
      ? 'недоступен'
      : !model.gateKnown
        ? 'gate ?'
        : model.cascadeDegraded
          ? 'degraded'
          : model.entry.health === 'degraded'
            ? 'частично доступен'
            : 'Entry · работает';
  const ruNetHealth: AuroraHealth = model.entry && model.entry.health === 'healthy' ? 'healthy' : (model.entry?.health ?? 'unknown');

  let hint: ReactNode;
  if (!model.loaded) {
    hint = error ? (
      <>Не удалось получить статус маршрутов — данные временно недоступны.</>
    ) : (
      <>Загружаем статус маршрутов…</>
    );
  } else if (!activeUser) {
    hint = compact ? (
      <>
        Нажмите на <b>Компьютер</b> или <b>Телефон</b> — маршрут подсветится, а ниже появится описание этапов.
      </>
    ) : (
      <>
        Наведите на <b>Компьютер</b> или <b>Телефон</b> — маршрут подсветится, по нему побегут точки, а на каждом
        этапе появятся подсказки. Нажмите, чтобы зафиксировать маршрут.
      </>
    );
  } else if (activeUser === 'computer') {
    hint = targetDirect ? (
      <>
        <b>Компьютер</b> → AvariKeys → <b>{targetDirect.name}</b>{' '}
        <span className="ak-hint-cc">
          <CountryFlag code={targetDirect.country} variant="xs" /> {countryName(targetDirect.country)}
        </span>{' '}
        · прямой маршрут
        {healthyDirect.length > 1 ? (
          <span className="ak-hint-sub"> (повторное наведение выберет другой здоровый узел)</span>
        ) : null}
      </>
    ) : (
      <>
        <b>Компьютер</b> → AvariKeys · нет здоровых Direct-узлов
      </>
    );
  } else if (!model.entry || !isUsableHealth(model.entry.health)) {
    hint = (
      <>
        <b>Телефон</b> → AvariKeys · каскад недоступен: нет здорового Entry
        {model.cascadeReason ? <span className="ak-hint-sub"> ({model.cascadeReason}, Direct при этом работает)</span> : null}
      </>
    );
  } else if (!model.gateKnown) {
    hint = (
      <>
        <b>Телефон</b> → AvariKeys → <b>{model.entry.name}</b>{' '}
        <span className="ak-hint-cc">
          <CountryFlag code={model.entry.country} variant="xs" /> {countryName(model.entry.country)}
        </span>{' '}
        · gate недоступен, активный выход неизвестен
      </>
    );
  } else if (!model.cascadeAvailable) {
    hint = (
      <>
        <b>Телефон</b> → AvariKeys → <b>{model.entry.name}</b> · каскад недоступен
        <span className="ak-hint-sub"> ({model.cascadeReason ?? 'нет здорового выхода'})</span>
      </>
    );
  } else if (model.activeExit) {
    hint = (
      <>
        <b>Телефон</b> → AvariKeys → <b>{model.entry.name}</b>{' '}
        <span className="ak-hint-cc">
          <CountryFlag code={model.entry.country} variant="xs" />
        </span>{' '}
        → <b>{model.activeExit.name}</b>{' '}
        <span className="ak-hint-cc">
          <CountryFlag code={model.activeExit.country} variant="xs" /> {countryName(model.activeExit.country)}
        </span>{' '}
        + ветка РуНет · каскадный маршрут
        {model.cascadeDegraded ? <span className="ak-hint-sub"> (degraded · 1 здоровый Exit)</span> : null}
      </>
    );
  } else {
    hint = (
      <>
        <b>Телефон</b> → AvariKeys → <b>{model.entry.name}</b> · каскадный маршрут
      </>
    );
  }

  const makeServerTip = (
    key: string,
    node: AuroraNodeView,
    role: string,
  ): AuroraServerTip => ({
    key,
    name: node.name,
    country: node.country,
    role,
    health: node.health,
    lastChecked: node.lastChecked,
  });

  const serverTipHandlers = (tip: AuroraServerTip) => ({
    onMouseEnter: () => setServerTip(tip),
    onMouseLeave: () => setServerTip((prev) => (prev?.key === tip.key ? null : prev)),
    onFocus: () => setServerTip(tip),
    onBlur: () => setServerTip((prev) => (prev?.key === tip.key ? null : prev)),
  });

  const renderServerTip = (tip: AuroraServerTip) =>
    serverTip?.key === tip.key ? (
      <span className="ak-server-tip" role="tooltip" data-testid={`server-tip-${tip.key}`}>
        <span className="ak-server-tip__head">
          <CountryFlag code={tip.country} variant="xs" />
          <strong>{tip.name}</strong>
        </span>
        <span className={`ak-server-tip__status ak-server-tip__status--${healthTone(tip.health)}`}>
          <i className={`ak-dot ak-dot--${healthTone(tip.health)}`} aria-hidden="true" />
          {serverTipStatus(tip.health)}
        </span>
        <span className="ak-server-tip__meta">
          {tip.role} · проверено {formatDateTime(tip.lastChecked, '—')}
        </span>
      </span>
    ) : null;

  return (
    <div ref={rootRef} className={`ak-aurora${compact ? ' ak-aurora--compact' : ''}`} data-surface={surface}>
      <div className="ak-card" data-active-user={activeUser ?? ''}>
        <div className="ak-bar">
          <span className="ak-eyebrow">AvariKeys · карта маршрутов</span>
          <span className="ak-live">
            <i aria-hidden="true" /> {generatedLabel}
          </span>
        </div>
        <div
          className="ak-scene"
          ref={sceneRef}
          data-active-user={activeUser ?? ''}
          data-loading={!model.loaded ? 'true' : 'false'}
          onClick={onSceneClick}
        >
          {showBackdrop && (
            <div className="ak-plx" aria-hidden="true">
              <div className="ak-plx-glow ak-plx-glow--1" />
              <div className="ak-plx-glow ak-plx-glow--2" />
              <svg className="ak-plx-layer ak-plx-layer--far" viewBox="0 0 1000 460" preserveAspectRatio="none">
                {makeStars(32, 1, 0.8, 0.8)}
              </svg>
              <svg className="ak-plx-layer ak-plx-layer--mid" viewBox="0 0 1000 460" preserveAspectRatio="none">
                {makeStars(18, 2, 1.2, 0.95)}
              </svg>
              <svg className="ak-plx-layer ak-plx-layer--near" viewBox="0 0 1000 460" preserveAspectRatio="none">
                {makeStars(9, 3, 1.9, 1)}
              </svg>
              <span className="ak-plx-arc ak-plx-arc--1" />
              <span className="ak-plx-arc ak-plx-arc--2" />
            </div>
          )}
          <svg className="ak-edge-layer" ref={svgRef} aria-hidden="true" />

          <div className="ak-users">
            <button
              type="button"
              className="ak-user"
              data-ak-node="user-computer"
              data-ak-user="computer"
              aria-label="Компьютер — прямой маршрут"
              aria-pressed={activeUser === 'computer'}
              onMouseEnter={() => onUserEnter('computer')}
              onMouseLeave={() => onUserLeave('computer')}
              onFocus={() => onUserFocus('computer')}
              onBlur={() => onUserBlur('computer')}
              onClick={(e) => onUserClick('computer', e)}
              onKeyDown={(e) => onKeyDownUser('computer', e)}
            >
              <span className="ak-user-ico" aria-hidden="true">
                <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round">
                  <rect x="3" y="4" width="18" height="12" rx="2" />
                  <path d="M8 20h8M12 16v4" />
                </svg>
              </span>
              <span className="ak-user-txt">
                <strong>Компьютер</strong>
                <small>прямой</small>
              </span>
            </button>
            <button
              type="button"
              className="ak-user"
              data-ak-node="user-phone"
              data-ak-user="phone"
              aria-label="Телефон — каскадный маршрут"
              aria-pressed={activeUser === 'phone'}
              onMouseEnter={() => onUserEnter('phone')}
              onMouseLeave={() => onUserLeave('phone')}
              onFocus={() => onUserFocus('phone')}
              onBlur={() => onUserBlur('phone')}
              onClick={(e) => onUserClick('phone', e)}
              onKeyDown={(e) => onKeyDownUser('phone', e)}
            >
              <span className="ak-user-ico" aria-hidden="true">
                <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round">
                  <rect x="7" y="2" width="10" height="20" rx="2.5" />
                  <path d="M11 18h2" />
                </svg>
              </span>
              <span className="ak-user-txt">
                <strong>Телефон</strong>
                <small>каскад</small>
              </span>
            </button>
          </div>

          <div className="ak-app" data-ak-node="app">
            <div className="ak-orb">
              <span className="ak-ring" aria-hidden="true" />
              <span className="ak-ring ak-ring--2" aria-hidden="true" />
              <img className="ak-mark" src={markUrl} alt="" />
            </div>
            <strong>AvariKeys</strong>
            <small>Avari Server Gate</small>
          </div>

          <div className="ak-col ak-col-direct">
            <div className="ak-col-label">
              <span>Прямые серверы</span>
              <b>{directLabel}</b>
            </div>
            {model.directNodes.map((n) => {
              const tip = makeServerTip(`direct-${n.id}`, n, 'Direct');
              return (
                <div
                  key={n.id}
                  className={`ak-node${healthNodeClass(n.health)}`}
                  data-ak-node={`direct-${n.id}`}
                  aria-label={`${n.name} · ${healthWord(n.health)}`}
                  tabIndex={0}
                  {...serverTipHandlers(tip)}
                >
                  <span className="ak-flag">
                    <CountryFlag code={n.country} variant="sm" />
                  </span>
                  <span className="ak-name">{n.name}</span>
                  <span className={`ak-dot ak-dot--${healthTone(n.health)}`} title={healthWord(n.health)} aria-hidden="true" />
                  {renderServerTip(tip)}
                </div>
              );
            })}
            {model.loaded && model.directNodes.length === 0 && <div className="ak-placeholder">Нет Direct-узлов</div>}
          </div>

          <div className="ak-col ak-col-cascade">
            <div className="ak-col-label">
              <span>Каскадный сервер</span>
              {cascadeNote ? <span className="ak-col-note">{cascadeNote}</span> : null}
            </div>
            {entries.length > 0 ? (
              entries.map((entry) => {
                const tip = makeServerTip('cascade', entry, 'Entry');
                return (
                  <div
                    key={entry.id}
                    className={`ak-node ak-node--cascade${healthNodeClass(entry.health)}`}
                    data-ak-node="cascade"
                    aria-label={`${entry.name} · ${healthWord(entry.health)}`}
                    tabIndex={0}
                    {...serverTipHandlers(tip)}
                  >
                    <span className="ak-flag">
                      <CountryFlag code={entry.country} variant="sm" />
                    </span>
                    <span className="ak-name">{entry.name}</span>
                    <span className={`ak-dot ak-dot--${healthTone(entry.health)}`} title={healthWord(entry.health)} aria-hidden="true" />
                    {renderServerTip(tip)}
                  </div>
                );
              })
            ) : (
              <div className="ak-node ak-node--cascade is-unk ak-placeholder-node" data-ak-node="cascade">
                <span className="ak-name">{model.loaded ? 'Нет Entry' : 'Загрузка…'}</span>
                <span className="ak-dot ak-dot--unk" aria-hidden="true" />
              </div>
            )}
          </div>

          <div className="ak-col ak-col-exits">
            <div className="ak-col-label">
              <span>Выходы</span>
              <b>{exitsLabel}</b>
            </div>
            {model.exits.map((x) => {
              const tip = makeServerTip(`exit-${x.id}`, x, x.active ? 'Активный Exit' : 'Exit');
              return (
                <div
                  key={x.id}
                  className={`ak-node ak-node--exit${x.active ? ' is-active-node' : ''}${healthNodeClass(x.health)}`}
                  data-ak-node={`exit-${x.id}`}
                  aria-label={`${x.name} · ${healthWord(x.health)}`}
                  tabIndex={0}
                  {...serverTipHandlers(tip)}
                >
                  <span className="ak-flag">
                    <CountryFlag code={x.country} variant="sm" />
                  </span>
                  <span className="ak-name">{x.name}</span>
                  {x.active ? <span className="ak-tag">активный</span> : null}
                  <span className={`ak-dot ak-dot--${healthTone(x.health)}`} title={healthWord(x.health)} aria-hidden="true" />
                  {renderServerTip(tip)}
                </div>
              );
            })}
            <div className="ak-sublabel">
              <span>РуНет</span>
              <span>интернет РФ</span>
            </div>
            <div
              className={`ak-node ak-node--runet${healthNodeClass(ruNetHealth)}`}
              data-ak-node="runet"
              aria-label={`РуНет · интернет РФ · ${healthWord(ruNetHealth)}`}
            >
              <span className="ak-flag">
                <CountryFlag code="RU" variant="sm" />
              </span>
              <span className="ak-name">РуНет</span>
              <span className={`ak-dot ak-dot--${healthTone(ruNetHealth)}`} title={healthWord(ruNetHealth)} aria-hidden="true" />
            </div>
          </div>

          <div className="ak-tip-layer" aria-hidden="true" />
        </div>
        <div className="ak-hint">
          <span className="ak-hint-dot" aria-hidden="true" />
          <span>{hint}</span>
        </div>
        {compact && stages.length > 0 ? (
          <div className="ak-story" aria-live="polite">
            {stages.map((stage, i) => (
              <div key={`${stage.node}-${i}`} className="ak-story-step" data-tone={stage.tone ?? 'cascade'}>
                <span className="ak-story-num">{i + 1}</span>
                <span>{stage.text}</span>
              </div>
            ))}
          </div>
        ) : null}
      </div>
    </div>
  );
}
