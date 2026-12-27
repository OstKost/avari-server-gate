import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { CascadeOverviewResponse, CascadeProtocolView, Node, NodeDiagnostic, Protocol } from '../../api/types';
import { PROTOCOL_LABELS } from '../../api/types';
import { CountryFlag, countryName } from '../../ds/ui';
import { formatDateTime } from '../../lib/format';
import { blockTypeLabel, isUsableHealth, nodeEffectiveHealth } from '../../lib/diagnostics';
import markUrl from '../../ds/assets/avari-mark.svg';
import './pult.css';

export type PultHealth = 'healthy' | 'degraded' | 'unhealthy' | 'unknown';

interface PultNode {
  id: string;
  name: string;
  country: string;
  slug: string;
  gateExitId: string;
  health: PultHealth;
  protocols: Protocol[];
  roles: string[];
  lastChecked: string | null;
  enabled: boolean;
  adminOnly: boolean;
  blockType?: NodeDiagnostic['block_type'];
}

export interface PultExit extends PultNode {
  activeProtos: Protocol[];
  egress: PultHealth;
}

export interface PultProtocolView {
  protocol: Protocol;
  gateKnown: boolean;
  available: boolean;
  degraded: boolean;
  reason: string | null;
  activeExitId: string | null;
}

export interface PultModel {
  loaded: boolean;
  observedAt: string | null;
  entries: PultNode[];
  primaryEntry: PultNode | null;
  exits: PultExit[];
  direct: PultNode[];
  servers: Map<string, PultNode>;
  protocols: PultProtocolView[];
  healthyExits: number;
  healthyDirect: number;
  directAvailable: boolean;
  directPartial: number;
  gateKnownCount: number;
  gateUnknownCount: number;
  cascadeTone: 'ok' | 'warn' | 'bad';
  cascadeLabel: string;
  cascadeSub: string;
  gateTone: 'ok' | 'warn';
  gateLabel: string;
  gateSub: string;
  directTone: 'ok' | 'warn' | 'bad';
}

const PROTO_ORDER: Protocol[] = ['awg', 'hy2', 'mieru'];
const EMPTY_MODEL: PultModel = {
  loaded: false,
  observedAt: null,
  entries: [],
  primaryEntry: null,
  exits: [],
  direct: [],
  servers: new Map(),
  protocols: [],
  healthyExits: 0,
  healthyDirect: 0,
  directAvailable: false,
  directPartial: 0,
  gateKnownCount: 0,
  gateUnknownCount: 0,
  cascadeTone: 'warn',
  cascadeLabel: 'нет данных',
  cascadeSub: 'ожидаем снимок маршрутов',
  gateTone: 'warn',
  gateLabel: 'неизвестен',
  gateSub: 'нет данных о Gate',
  directTone: 'bad',
};

function nodeHealth(node: Node | undefined): PultHealth {
  if (!node) return 'unknown';
  const effective = nodeEffectiveHealth(node);
  if (effective === 'degraded') return 'degraded';
  if (effective === 'unhealthy' || !node.health.gate_reachable) return 'unhealthy';
  if (effective === 'healthy') return 'healthy';
  return 'unknown';
}

function usablePultHealth(health: PultHealth): boolean {
  return isUsableHealth(health as Parameters<typeof isUsableHealth>[0]);
}

function healthRank(health: PultHealth): number {
  return health === 'healthy' ? 0 : health === 'degraded' ? 1 : health === 'unknown' ? 2 : 3;
}

function toPultNode(node: Node): PultNode {
  const protocols = PROTO_ORDER.filter((p) => node.capabilities.some((c) => c.protocol === p));
  const roles: string[] = [];
  if (node.capabilities.some((c) => c.cascade_entry)) roles.push('Entry');
  if (node.capabilities.some((c) => c.cascade_exit)) roles.push('Exit');
  if (node.capabilities.some((c) => c.direct)) roles.push('Direct');
  return {
    id: node.node_id,
    name: node.display_name,
    country: node.country,
    slug: node.slug,
    gateExitId: node.gate_exit_id || node.slug,
    health: nodeHealth(node),
    protocols: protocols.length ? protocols : PROTO_ORDER,
    roles,
    lastChecked: node.diagnostics?.checked_at ?? node.health.last_checked ?? null,
    enabled: node.enabled,
    adminOnly: node.admin_only,
    blockType: node.diagnostics?.block_type,
  };
}

function protocolView(p: CascadeProtocolView): PultProtocolView {
  return {
    protocol: p.protocol,
    gateKnown: p.gate_state === 'known',
    available: p.gate_state === 'known' && p.available,
    degraded: p.gate_state === 'known' && p.available && p.degraded,
    reason: p.reason?.code ?? null,
    activeExitId: p.gate_state === 'known' ? (p.active_exit?.node_id ?? null) : null,
  };
}

/** Строит модель админского Пульта из /v1/admin/nodes и /v1/admin/cascades. */
export function buildPultModel(nodes: Node[], overview: CascadeOverviewResponse | null): PultModel {
  if (!overview) return EMPTY_MODEL;
  const enabledNodes = nodes.filter((n) => n.enabled);
  const servers = new Map<string, PultNode>();
  enabledNodes.forEach((n) => servers.set(n.node_id, toPultNode(n)));

  const protocols = [...overview.protocols]
    .sort((a, b) => PROTO_ORDER.indexOf(a.protocol) - PROTO_ORDER.indexOf(b.protocol))
    .map(protocolView);

  const entryIds: string[] = [];
  overview.protocols.forEach((p) => {
    p.entry_nodes.forEach((en) => {
      if (!entryIds.includes(en.node_id)) entryIds.push(en.node_id);
    });
  });
  enabledNodes.forEach((n) => {
    if (!entryIds.includes(n.node_id) && n.capabilities.some((c) => c.cascade_entry)) entryIds.push(n.node_id);
  });
  const entries = entryIds
    .map((id) => servers.get(id))
    .filter((x): x is PultNode => !!x)
    .sort((a, b) => healthRank(a.health) - healthRank(b.health));
  const primaryEntry = entries.find((e) => e.health === 'healthy') ?? entries.find((e) => e.health === 'degraded') ?? entries[0] ?? null;

  const exitIds: string[] = [];
  const egressMap = new Map<string, PultHealth>();
  const exitNodeHealth = new Map<string, PultHealth>();
  overview.protocols.forEach((p) => {
    (p.exit_pool?.exits ?? []).forEach((ex) => {
      if (!exitIds.includes(ex.node_id)) exitIds.push(ex.node_id);
      if (!egressMap.has(ex.node_id) || ex.egress_health === 'healthy') egressMap.set(ex.node_id, ex.egress_health);
      if (!exitNodeHealth.has(ex.node_id)) exitNodeHealth.set(ex.node_id, ex.node_health);
    });
  });
  enabledNodes.forEach((n) => {
    if (!exitIds.includes(n.node_id) && n.capabilities.some((c) => c.cascade_exit)) exitIds.push(n.node_id);
  });
  const exits: PultExit[] = exitIds
    .map((id) => {
      const base = servers.get(id);
      if (!base) return null;
      const activeProtos = overview.protocols
        .filter((p) => p.gate_state === 'known' && p.active_exit?.node_id === id)
        .map((p) => p.protocol)
        .sort((a, b) => PROTO_ORDER.indexOf(a) - PROTO_ORDER.indexOf(b));
      const health = base.health !== 'unknown' ? base.health : (exitNodeHealth.get(id) ?? 'unknown');
      return {
        ...base,
        health,
        activeProtos,
        egress: egressMap.get(id) ?? 'unknown',
      };
    })
    .filter((x): x is PultExit => !!x)
    .sort((a, b) => {
      if (a.activeProtos.length !== b.activeProtos.length) return b.activeProtos.length - a.activeProtos.length;
      if (a.health !== b.health) return healthRank(a.health) - healthRank(b.health);
      return a.name.localeCompare(b.name);
    });

  const direct = enabledNodes
    .filter((n) => n.capabilities.some((c) => c.direct))
    .map((n) => servers.get(n.node_id))
    .filter((x): x is PultNode => !!x);
  const healthyDirect = direct.filter((d) => usablePultHealth(d.health)).length;
  const directPartial = direct.filter((d) => d.health === 'degraded').length;
  const healthyExits = exits.filter((e) => usablePultHealth(e.health)).length;

  const gateKnownCount = protocols.filter((p) => p.gateKnown).length;
  const gateUnknownCount = protocols.length - gateKnownCount;
  const okCount = protocols.filter((p) => p.available).length;
  const anyDegraded = protocols.some((p) => p.degraded);
  const allGateKnown = protocols.length > 0 && gateUnknownCount === 0;

  let cascadeTone: 'ok' | 'warn' | 'bad' = 'ok';
  let cascadeLabel = 'Работает';
  if (protocols.length === 0) {
    cascadeTone = 'warn';
    cascadeLabel = 'нет данных';
  } else if (gateUnknownCount === protocols.length) {
    cascadeTone = 'warn';
    cascadeLabel = 'gate неизвестен';
  } else if (gateUnknownCount > 0) {
    cascadeTone = 'warn';
    cascadeLabel = `${gateUnknownCount} из ${protocols.length} gate ?`;
  } else if (okCount === 0) {
    cascadeTone = 'bad';
    cascadeLabel = 'Недоступен';
  } else if (okCount < protocols.length) {
    cascadeTone = 'warn';
    cascadeLabel = `${okCount} из ${protocols.length} протоколов`;
  } else if (anyDegraded) {
    cascadeTone = 'warn';
    cascadeLabel = '1 Exit · degraded';
  }

  let cascadeSub: string;
  const firstReason = protocols.find((p) => p.reason)?.reason ?? null;
  if (protocols.length === 0) cascadeSub = 'ожидаем снимок маршрутов';
  else if (gateUnknownCount > 0) cascadeSub = `${okCount} из ${protocols.length} протоколов · gate_state: unknown`;
  else if (!primaryEntry || entries.every((e) => !usablePultHealth(e.health))) cascadeSub = `нет здорового Entry${firstReason ? ' · ' + firstReason : ''}`;
  else if (healthyExits === 0) cascadeSub = `0 из ${exits.length} Exit${firstReason ? ' · ' + firstReason : ''}`;
  else cascadeSub = `${okCount} из ${protocols.length} протоколов · ${healthyExits} из ${exits.length} Exit${anyDegraded ? ' · degraded' : ''}`;

  const gateTone: 'ok' | 'warn' = allGateKnown ? 'ok' : 'warn';
  const gateLabel = allGateKnown ? 'известен' : gateUnknownCount === protocols.length ? 'неизвестен' : `${gateUnknownCount} из ${protocols.length} ?`;
  const gateSub = allGateKnown
    ? `${anyDegraded ? 'пул Exit: degraded · ' : 'пул Exit: '}${healthyExits} из ${exits.length} здоровы`
    : 'активный Exit и пул неизвестны';

  return {
    loaded: true,
    observedAt: overview.observed_at,
    entries,
    primaryEntry,
    exits,
    direct,
    servers,
    protocols,
    healthyExits,
    healthyDirect,
    directAvailable: healthyDirect > 0,
    directPartial,
    gateKnownCount,
    gateUnknownCount,
    cascadeTone,
    cascadeLabel,
    cascadeSub,
    gateTone,
    gateLabel,
    gateSub,
    directTone: healthyDirect === 0 ? 'bad' : directPartial > 0 ? 'warn' : 'ok',
  };
}

/* ------------------------------------------------------------------ */
/* Geometry & animation                                               */
/* ------------------------------------------------------------------ */

const ACTIVE_OFFSETS = [0, 0.18, 0.36, 0.54, 0.72, 0.9];
const IDLE_OFFSETS = [0, 0.5];
const ACTIVE_DUR = 2.4;
const IDLE_DUR = 4.2;
const MAX_DOTS = 6;

type Side = 'left' | 'right';
type EdgeState = 'ok' | 'warn' | 'bad';

interface EdgeSpec {
  id: string;
  from: string;
  to: string;
  fs: Side;
  ff: number;
  ts: Side;
  tf: number;
  lane: number;
  kind: 'direct' | 'cascade' | 'exit';
  state: EdgeState;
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
  samples: Array<{ x: number; y: number }> | null;
  denseStyle: boolean | null;
  visibleDots: number;
}

interface FlowState {
  scene: HTMLDivElement;
  svg: SVGSVGElement;
  edges: EdgeRuntime[];
  raf: number;
  last: number;
  ro: ResizeObserver | null;
  canAnimate: boolean;
}

function num(v: number): number {
  return Math.round(v * 100) / 100;
}

function roundedPolyline(pts: Array<{ x: number; y: number }>, radius: number): string {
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
  return `${d} L ${num(last.x)} ${num(last.y)}`;
}

function orthoD(p1: { x: number; y: number }, p2: { x: number; y: number }, lane: number): string {
  if (Math.abs(p1.y - p2.y) < 0.8) return `M ${num(p1.x)} ${num(p1.y)} L ${num(p2.x)} ${num(p2.y)}`;
  const spanX = Math.abs(p2.x - p1.x);
  const maxOff = Math.max(0, spanX / 2 - 16);
  const off = Math.max(-maxOff, Math.min(maxOff, lane * 7));
  const midX = (p1.x + p2.x) / 2 + off;
  return roundedPolyline([p1, { x: midX, y: p1.y }, { x: midX, y: p2.y }, p2], 10);
}

function anchor(el: Element, scene: Element, side: Side, frac: number): { x: number; y: number } {
  const r = el.getBoundingClientRect();
  const c = scene.getBoundingClientRect();
  const x = r.left - c.left;
  const y = r.top - c.top;
  if (side === 'left') return { x, y: y + r.height * frac };
  return { x: x + r.width, y: y + r.height * frac };
}

function seedDots(offsets: number[], dur: number, index: number): Array<{ p: number }> {
  return offsets.map((offset) => ({ p: (offset + (index * 0.35) / dur) % 1 }));
}

function nodeEl(scene: Element, key: string): HTMLElement | null {
  return scene.querySelector<HTMLElement>(`[data-node="${key}"]`);
}

function entryKey(id: string): string {
  return `cascade-${id}`;
}

function edgeStateFor(spec: Omit<EdgeSpec, 'state'>, model: PultModel): EdgeState {
  if (spec.kind === 'direct') {
    const node = model.direct.find((d) => `direct-${d.id}` === spec.to);
    return !node ? 'ok' : node.health === 'healthy' ? 'ok' : node.health === 'unhealthy' ? 'bad' : 'warn';
  }
  if (spec.kind === 'cascade') {
    const id = spec.to.startsWith('cascade-') ? spec.to.slice(8) : '';
    const entry = model.entries.find((e) => e.id === id);
    if (entry && entry.health === 'unhealthy') return 'bad';
    if (!entry || !usablePultHealth(entry.health)) return 'warn';
    if (model.gateUnknownCount > 0) return 'warn';
    if (entry.health === 'degraded') return 'warn';
    return 'ok';
  }
  const id = spec.to.startsWith('exit-') ? spec.to.slice(5) : '';
  const exit = model.exits.find((e) => e.id === id);
  if (exit && exit.health === 'unhealthy') return 'bad';
  if (exit && !usablePultHealth(exit.health)) return 'warn';
  if (model.gateUnknownCount > 0) return 'warn';
  if (!model.entries.some((e) => usablePultHealth(e.health))) return 'bad';
  if (model.healthyExits === 0) return 'bad';
  if (exit && exit.health === 'degraded') return 'warn';
  return 'ok';
}

function buildEdgeSpecs(model: PultModel): EdgeSpec[] {
  const specs: EdgeSpec[] = [];
  const directNodes = model.direct;
  directNodes.forEach((n, i) => {
    const total = directNodes.length;
    const frac = total > 1 ? 0.2 + 0.6 * (i / (total - 1)) : 0.5;
    const raw = {
      id: `hub-direct-${n.id}`,
      from: 'hub',
      to: `direct-${n.id}`,
      fs: 'left' as Side,
      ff: frac,
      ts: 'right' as Side,
      tf: 0.5,
      // Слева: lane растёт вместе с i — дорожки не пересекаются.
      lane: i - (total - 1) / 2,
      kind: 'direct' as const,
    };
    specs.push({ ...raw, state: edgeStateFor(raw, model) });
  });

  const entries = model.entries;
  entries.forEach((e, i) => {
    const total = entries.length;
    const frac = total > 1 ? 0.28 + 0.44 * (i / (total - 1)) : 0.5;
    const raw = {
      id: `hub-cascade-${e.id}`,
      from: 'hub',
      to: entryKey(e.id),
      fs: 'right' as Side,
      ff: frac,
      ts: 'left' as Side,
      tf: 0.5,
      // Справа: lane убывает с i, чтобы веер не пересекался.
      lane: (total - 1) / 2 - i,
      kind: 'cascade' as const,
    };
    specs.push({ ...raw, state: edgeStateFor(raw, model) });
  });

  const primaryKey = model.primaryEntry ? entryKey(model.primaryEntry.id) : null;
  const branches = model.exits.map((x) => ({
    node: `exit-${x.id}`,
    id: `cascade-exit-${x.id}`,
  }));
  if (primaryKey) {
    branches.forEach((b, i) => {
      const total = branches.length;
      const frac = total > 1 ? 0.22 + 0.56 * (i / (total - 1)) : 0.5;
      const raw = {
        id: b.id,
        from: primaryKey,
        to: b.node,
        fs: 'right' as Side,
        ff: frac,
        ts: 'left' as Side,
        tf: 0.5,
        // Слева -> направо: lane убывает с i, дорожки не пересекаются.
        lane: (total - 1) / 2 - i,
        kind: 'exit' as const,
      };
      specs.push({ ...raw, state: edgeStateFor(raw, model) });
    });
  }
  return specs;
}

function createEdges(svg: SVGSVGElement, specs: EdgeSpec[]): EdgeRuntime[] {
  const S = 'http://www.w3.org/2000/svg';
  while (svg.firstChild) svg.removeChild(svg.firstChild);
  return specs.map((spec, index) => {
    const g = document.createElementNS(S, 'g');
    g.setAttribute('class', 'edge-group');
    const path = document.createElementNS(S, 'path');
    path.setAttribute('class', `flow-path${spec.state !== 'ok' ? ` state-${spec.state}` : ''}`);
    g.appendChild(path);
    const pstart = document.createElementNS(S, 'circle');
    pstart.setAttribute('r', '2.4');
    pstart.setAttribute('class', `port-dot${spec.state !== 'ok' ? ` state-${spec.state}` : ''}`);
    g.appendChild(pstart);
    const pend = document.createElementNS(S, 'circle');
    pend.setAttribute('r', '2.4');
    pend.setAttribute('class', `port-dot${spec.state !== 'ok' ? ` state-${spec.state}` : ''}`);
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
    const activeColor =
      spec.state === 'bad' ? '#e27777' : spec.state === 'warn' ? '#e5b85c' : spec.kind === 'direct' ? '#d9b96e' : '#6ea8c4';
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
      activeColor,
      samples: null,
      denseStyle: null,
      visibleDots: 0,
    };
  });
}

const PATH_SAMPLES = 64;

/** Кэширует точки пути, чтобы не дёргать getTotalLength/getPointAtLength каждый кадр. */
function sampleEdgePath(edge: EdgeRuntime): void {
  edge.samples = null;
  const path = edge.path as SVGPathElement & { getTotalLength?: () => number; getPointAtLength?: (d: number) => DOMPoint };
  if (typeof path.getTotalLength !== 'function' || typeof path.getPointAtLength !== 'function') return;
  let len = 0;
  try {
    len = path.getTotalLength();
  } catch {
    return;
  }
  if (!len || !Number.isFinite(len)) return;
  const samples: Array<{ x: number; y: number }> = [];
  for (let i = 0; i <= PATH_SAMPLES; i++) {
    try {
      const pt = path.getPointAtLength((len * i) / PATH_SAMPLES);
      samples.push({ x: pt.x, y: pt.y });
    } catch {
      return;
    }
  }
  edge.samples = samples;
}

function placeCircle(edge: EdgeRuntime, circle: SVGCircleElement, offset: number): void {
  const samples = edge.samples;
  if (!samples) return;
  const n = samples.length - 1;
  const pos = Math.max(0, Math.min(1, offset)) * n;
  const idx = pos >= n ? n - 1 : Math.floor(pos);
  const t = pos - idx;
  const a = samples[idx];
  const b = samples[idx + 1];
  const x = a.x + (b.x - a.x) * t;
  const y = a.y + (b.y - a.y) * t;
  circle.setAttribute('cx', x.toFixed(2));
  circle.setAttribute('cy', y.toFixed(2));
}

function positionStatic(edge: EdgeRuntime): void {
  edge.circles.forEach((c) => c.setAttribute('opacity', '0'));
  edge.visibleDots = 0;
  edge.denseStyle = null;
  if (!edge.samples) return;
  const offsets = edge.active ? [0.18, 0.5, 0.82] : [0.5];
  offsets.forEach((off, i) => {
    const c = edge.circles[i];
    if (!c) return;
    placeCircle(edge, c, off);
    c.setAttribute('r', edge.active ? '3.4' : '2');
    c.setAttribute('fill', edge.active ? edge.activeColor : '#8fc7d8');
    c.setAttribute('opacity', edge.active ? '1' : '0.62');
  });
}

function layoutEdges(flow: FlowState): void {
  const sr = flow.scene.getBoundingClientRect();
  const w = Math.max(1, sr.width);
  const h = Math.max(1, sr.height);
  flow.svg.setAttribute('width', String(w));
  flow.svg.setAttribute('height', String(h));
  flow.svg.setAttribute('viewBox', `0 0 ${w} ${h}`);
  flow.edges.forEach((edge) => {
    const fromEl = nodeEl(flow.scene, edge.spec.from);
    const toEl = nodeEl(flow.scene, edge.spec.to);
    if (!fromEl || !toEl) return;
    const p1 = anchor(fromEl, flow.scene, edge.spec.fs, edge.spec.ff);
    const p2 = anchor(toEl, flow.scene, edge.spec.ts, edge.spec.tf);
    edge.path.setAttribute('d', orthoD(p1, p2, edge.spec.lane));
    edge.pstart.setAttribute('cx', String(num(p1.x)));
    edge.pstart.setAttribute('cy', String(num(p1.y)));
    edge.pend.setAttribute('cx', String(num(p2.x)));
    edge.pend.setAttribute('cy', String(num(p2.y)));
    sampleEdgePath(edge);
    if (!flow.canAnimate) positionStatic(edge);
  });
}

function setEdgeActive(edge: EdgeRuntime, active: boolean): void {
  if (edge.active === active) return;
  edge.active = active;
  edge.path.classList.toggle('is-active', active);
  edge.pstart.classList.toggle('is-active', active);
  edge.pend.classList.toggle('is-active', active);
  if (active) {
    edge.path.style.stroke = edge.activeColor;
    edge.path.style.opacity = '0.95';
    edge.path.style.strokeDasharray = 'none';
    edge.pstart.style.fill = edge.activeColor;
    edge.pend.style.fill = edge.activeColor;
    edge.mode = 'active';
    edge.dots = seedDots(ACTIVE_OFFSETS, ACTIVE_DUR, edge.index);
  } else {
    edge.path.style.stroke = '';
    edge.path.style.opacity = '';
    edge.path.style.strokeDasharray = '';
    edge.pstart.style.fill = '';
    edge.pend.style.fill = '';
    if (edge.mode === 'active' || edge.mode === 'draining') {
      edge.mode = edge.dots.length ? 'draining' : 'idle';
      if (edge.mode === 'idle') edge.dots = seedDots(IDLE_OFFSETS, IDLE_DUR, edge.index);
    }
  }
}

function applyDotStyle(edge: EdgeRuntime, dense: boolean, from: number, to: number): void {
  const r = dense ? '3.6' : '2.1';
  const fill = dense ? edge.activeColor : '#8fc7d8';
  const opacity = dense ? '1' : '0.62';
  for (let i = from; i < to; i++) {
    const c = edge.circles[i];
    if (!c) continue;
    c.setAttribute('r', r);
    c.setAttribute('fill', fill);
    c.setAttribute('opacity', opacity);
  }
}

function tickFlow(flow: FlowState, now: number): void {
  const dt = Math.min((now - flow.last) / 1000, 0.05);
  flow.last = now;
  flow.edges.forEach((edge) => {
    if (!edge.samples) return;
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
    const count = edge.dots.length;
    const dense = edge.mode !== 'idle';
    if (edge.denseStyle !== dense) {
      edge.denseStyle = dense;
      applyDotStyle(edge, dense, 0, count);
      for (let i = count; i < edge.visibleDots; i++) edge.circles[i]?.setAttribute('opacity', '0');
      edge.visibleDots = count;
    } else if (count !== edge.visibleDots) {
      if (count > edge.visibleDots) {
        applyDotStyle(edge, dense, edge.visibleDots, count);
      } else {
        for (let i = count; i < edge.visibleDots; i++) edge.circles[i]?.setAttribute('opacity', '0');
      }
      edge.visibleDots = count;
    }
    for (let i = 0; i < count; i++) {
      placeCircle(edge, edge.circles[i], edge.dots[i].p);
    }
  });
}

function esc(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

function healthClass(h: PultHealth): string {
  return h === 'healthy' ? 'ok' : h === 'degraded' ? 'warn' : h === 'unhealthy' ? 'bad' : 'unk';
}
function healthWord(h: PultHealth): string {
  return h === 'healthy'
    ? 'Доступен'
    : h === 'degraded'
      ? 'Частично доступен'
      : h === 'unhealthy'
        ? 'Недоступен'
        : 'Неизвестно';
}
function nodeHealthClass(h: PultHealth): string {
  return h === 'unhealthy' ? ' is-bad' : h === 'degraded' ? ' is-warn' : h === 'unknown' ? ' is-unk' : '';
}
function protoShort(p: Protocol): string {
  return p === 'awg' ? 'AWG' : p === 'hy2' ? 'HY2' : 'Mieru';
}

function flagEmoji(cc: string): string {
  const code = String(cc || '').toUpperCase();
  if (!/^[A-Z]{2}$/.test(code)) return '🌐';
  return code.replace(/./g, (ch) => String.fromCodePoint(127397 + ch.charCodeAt(0)));
}
function tipHead(node: PultNode, health: PultHealth): string {
  return `<div class="tip-head"><span class="flag" aria-hidden="true">${flagEmoji(node.country)}</span><span class="th-name"><strong>${esc(node.name)}</strong><small>${esc(countryName(node.country))}</small></span><span class="badge st-${healthClass(health)}"><span class="dot st-${healthClass(health)}"></span><span>${healthWord(health)}</span></span></div>`;
}
function tipRow(k: string, v: string): string {
  return `<div class="tip-row"><span class="tip-k">${k}</span><span class="tip-v">${v}</span></div>`;
}
function blockTipRow(n: PultNode): string {
  if (!n.blockType || n.blockType === 'none' || n.blockType === 'unknown') return '';
  return tipRow('Диагностика', `<span class="tip-chip">${esc(blockTypeLabel(n.blockType))}</span>`);
}

function serverTipHtml(key: string, model: PultModel): string {
  const servers = model.servers;
  if (key.startsWith('direct-')) {
    const id = key.slice(7);
    const n = model.direct.find((x) => x.id === id);
    if (!n) return '';
    return (
      tipHead(n, n.health) +
      tipRow('Роль', 'Direct · прямой сервер') +
      tipRow('Протоколы', n.protocols.map((p) => `<span class="tip-chip">${PROTOCOL_LABELS[p]}</span>`).join('')) +
      tipRow('ID', `<code>${esc(n.gateExitId)}</code>`) +
      blockTipRow(n) +
      `<div class="tip-note">прямой профиль · проверка ${esc(formatDateTime(n.lastChecked, '—'))}</div>`
    );
  }
  if (key.startsWith('exit-')) {
    const id = key.slice(5);
    const n = model.exits.find((x) => x.id === id);
    if (!n) return '';
    const role = n.activeProtos.length ? 'Exit · активный: ' + n.activeProtos.map(protoShort).join(', ') : 'Exit · резерв';
    return (
      tipHead(n, n.health) +
      tipRow('Роль', esc(role)) +
      tipRow('Протоколы', n.protocols.map((p) => `<span class="tip-chip">${PROTOCOL_LABELS[p]}</span>`).join('')) +
      tipRow('ID', `<code>${esc(n.gateExitId)}</code>`) +
      tipRow('egress', `<span class="badge st-${healthClass(n.egress)}"><span class="dot st-${healthClass(n.egress)}"></span><span>${healthWord(n.egress)}</span></span>`) +
      blockTipRow(n) +
      `<div class="tip-note">${n.activeProtos.length ? 'выбран автоматически · gate_failover' : 'резерв пула Exit'} · проверка ${esc(formatDateTime(n.lastChecked, '—'))}</div>`
    );
  }
  if (key.startsWith('cascade-')) {
    const id = key.slice(8);
    const n = model.entries.find((x) => x.id === id) ?? servers.get(id);
    if (!n) return '';
    const activeText = model.protocols
      .map((p) => `${protoShort(p.protocol)} → ${p.activeExitId ? esc(model.exits.find((x) => x.id === p.activeExitId)?.name ?? '—') : '—'}`)
      .join(' · ');
    const gateText = model.gateUnknownCount === 0 ? 'известен' : model.gateUnknownCount === model.protocols.length ? 'неизвестен' : `${model.gateUnknownCount} из ${model.protocols.length} ?`;
    return (
      tipHead(n, n.health) +
      tipRow('Роль', 'Entry · каскадный сервер') +
      tipRow('Протоколы', n.protocols.map((p) => `<span class="tip-chip">${PROTOCOL_LABELS[p]}</span>`).join('')) +
      tipRow('ID', `<code>${esc(n.gateExitId)}</code>`) +
      tipRow('Gate', esc(gateText)) +
      tipRow('Маршруты', activeText) +
      blockTipRow(n) +
      `<div class="tip-note">gate_state: ${model.gateUnknownCount === 0 ? 'known' : 'unknown'}${model.cascadeTone === 'warn' && model.healthyExits === 1 ? ' · degraded' : ''} · проверка ${esc(formatDateTime(n.lastChecked, '—'))}</div>`
    );
  }
  return '';
}

function badgeClass(tone: string): string {
  return tone === 'ok' ? 'ok' : tone === 'bad' ? 'bad' : tone === 'warn' ? 'warn' : 'unk';
}

export function PultRoutes({
  nodes,
  cascades,
}: {
  nodes: Node[];
  cascades: CascadeOverviewResponse | null;
}) {
  const model = useMemo(() => buildPultModel(nodes, cascades), [nodes, cascades]);

  const rootRef = useRef<HTMLDivElement>(null);
  const sceneRef = useRef<HTMLDivElement>(null);
  const svgRef = useRef<SVGSVGElement>(null);
  const tipRef = useRef<HTMLDivElement>(null);
  const flowRef = useRef<FlowState | null>(null);

  const [hoverFocus, setHoverFocus] = useState<'cascade' | 'direct' | null>(null);
  const [pinnedFocus, setPinnedFocus] = useState<'cascade' | 'direct' | null>(null);
  const activeFocus = hoverFocus ?? pinnedFocus;

  const [tip, setTip] = useState<{ key: string; nodeId: string } | null>(null);
  const positionTipRef = useRef<() => void>(() => {});

  const primaryKey = model.primaryEntry ? entryKey(model.primaryEntry.id) : null;

  // Build graph & animations.
  useEffect(() => {
    const scene = sceneRef.current;
    const svg = svgRef.current;
    if (!scene || !svg) return;
    const specs = buildEdgeSpecs(model);
    const edges = createEdges(svg, specs);
    const firstPath = edges[0]?.path as (SVGPathElement & { getTotalLength?: () => number }) | undefined;
    const reduced = typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    const canAnimate = !reduced && !!firstPath && typeof firstPath.getTotalLength === 'function';
    const flow: FlowState = { scene, svg, edges, raf: 0, last: performance.now(), ro: null, canAnimate };
    flowRef.current = flow;
    layoutEdges(flow);
    const step = (now: number) => {
      if (flowRef.current !== flow) return;
      tickFlow(flow, now);
      flow.raf = requestAnimationFrame(step);
    };
    if (canAnimate) {
      flow.last = performance.now();
      flow.raf = requestAnimationFrame(step);
    }
    const relayout = () => {
      if (flowRef.current === flow) layoutEdges(flow);
    };
    if (typeof ResizeObserver !== 'undefined') {
      flow.ro = new ResizeObserver(relayout);
      flow.ro.observe(scene);
    } else {
      window.addEventListener('resize', relayout);
    }
    return () => {
      if (flow.raf) cancelAnimationFrame(flow.raf);
      flow.ro?.disconnect();
      window.removeEventListener('resize', relayout);
      while (svg.firstChild) svg.removeChild(svg.firstChild);
      if (flowRef.current === flow) flowRef.current = null;
    };
  }, [model]);

  // Apply route focus.
  useEffect(() => {
    const flow = flowRef.current;
    const scene = sceneRef.current;
    if (!flow || !scene) return;
    const nodeIds = new Set<string>();
    const edgeIds = new Set<string>();
    let picked: string | null = null;
    if (activeFocus === 'direct') {
      nodeIds.add('hub');
      model.direct.forEach((n) => {
        if (usablePultHealth(n.health)) {
          nodeIds.add(`direct-${n.id}`);
          edgeIds.add(`hub-direct-${n.id}`);
        }
      });
      picked = 'hub';
    } else if (activeFocus === 'cascade') {
      nodeIds.add('hub');
      model.entries.forEach((e) => {
        nodeIds.add(entryKey(e.id));
        edgeIds.add(`hub-cascade-${e.id}`);
      });
      if (model.gateUnknownCount === 0) {
        model.exits.forEach((x) => {
          if (x.activeProtos.length) {
            nodeIds.add(`exit-${x.id}`);
            edgeIds.add(`cascade-exit-${x.id}`);
          }
        });
      }
      if (primaryKey) picked = primaryKey;
    }
    scene.querySelectorAll<HTMLElement>('[data-node]').forEach((el) => {
      const id = el.dataset.node ?? '';
      el.classList.toggle('is-route', nodeIds.has(id));
      el.classList.toggle('is-picked', id === picked && activeFocus === 'direct');
      el.classList.toggle('is-picked-cascade', id === picked && activeFocus === 'cascade');
    });
    scene.classList.toggle('has-focus', !!activeFocus);
    flow.edges.forEach((edge) => {
      setEdgeActive(edge, edgeIds.has(edge.spec.id));
      if (!flow.canAnimate && typeof edge.path.getTotalLength === 'function') positionStatic(edge);
    });
  }, [activeFocus, model, primaryKey]);

  // Position admin tooltip next to hovered node. Пишем координаты напрямую в DOM,
  // чтобы каждый ховер не вызывал лишний ререндер и не пересоздавал ResizeObserver.
  useLayoutEffect(() => {
    if (!tip) return;
    const position = () => {
      const scene = sceneRef.current;
      const node = scene?.querySelector<HTMLElement>(`[data-node="${tip.nodeId}"]`);
      const el = tipRef.current;
      if (!scene || !node || !el) return;
      const sr = scene.getBoundingClientRect();
      const nr = node.getBoundingClientRect();
      const nL = nr.left - sr.left;
      const nT = nr.top - sr.top;
      const nB = nT + nr.height;
      const tw = el.offsetWidth;
      const th = el.offsetHeight;
      if (!tw || !th) return;
      let left = nL + (nr.width - tw) / 2;
      left = Math.max(8, Math.min(sr.width - tw - 8, left));
      const topPos = nT - th - 10;
      const bottomPos = nB + 10;
      let top: number;
      let placement: 'top' | 'bottom';
      if (topPos >= 6) {
        placement = 'top';
        top = topPos;
      } else if (bottomPos + th <= sr.height - 6) {
        placement = 'bottom';
        top = bottomPos;
      } else {
        placement = 'top';
        top = Math.max(6, Math.min(sr.height - th - 6, topPos));
      }
      const arrowX = Math.max(14, Math.min(tw - 14, nL + nr.width / 2 - left));
      el.style.left = `${left.toFixed(1)}px`;
      el.style.top = `${top.toFixed(1)}px`;
      el.style.setProperty('--arrow-x', `${arrowX.toFixed(1)}px`);
      el.dataset.placement = placement;
      el.classList.add('is-visible');
    };
    positionTipRef.current = position;
    position();
  }, [tip, model]);

  // Recompute tooltip position when the scene resizes.
  const hasTip = tip !== null;
  useEffect(() => {
    if (!hasTip) return;
    const scene = sceneRef.current;
    if (!scene) return;
    const recompute = () => positionTipRef.current();
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(recompute);
      ro.observe(scene);
      return () => ro?.disconnect();
    }
    window.addEventListener('resize', recompute);
    return () => window.removeEventListener('resize', recompute);
  }, [hasTip]);

  // Parallax: обновляем CSS-переменные не чаще кадра.
  useEffect(() => {
    const scene = sceneRef.current;
    if (!scene) return;
    if (typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    let frame = 0;
    let nextX = 0;
    let nextY = 0;
    const apply = () => {
      frame = 0;
      scene.style.setProperty('--px', nextX.toFixed(3));
      scene.style.setProperty('--py', nextY.toFixed(3));
    };
    const onMove = (e: PointerEvent) => {
      if (e.pointerType === 'touch') return;
      const r = scene.getBoundingClientRect();
      if (!r.width || !r.height) return;
      const nx = ((e.clientX - r.left) / r.width - 0.5) * 2;
      const ny = ((e.clientY - r.top) / r.height - 0.5) * 2;
      nextX = Math.max(-1, Math.min(1, nx));
      nextY = Math.max(-1, Math.min(1, ny));
      if (!frame) frame = requestAnimationFrame(apply);
    };
    const onLeave = () => {
      if (frame) {
        cancelAnimationFrame(frame);
        frame = 0;
      }
      nextX = 0;
      nextY = 0;
      apply();
    };
    scene.addEventListener('pointermove', onMove);
    scene.addEventListener('pointerleave', onLeave);
    return () => {
      if (frame) cancelAnimationFrame(frame);
      scene.removeEventListener('pointermove', onMove);
      scene.removeEventListener('pointerleave', onLeave);
    };
  }, []);

  const showTip = (nodeId: string, key: string) => {
    setTip((prev) => (prev && prev.key === key ? prev : { key, nodeId }));
  };
  const hideTip = (key: string) => {
    setTip((prev) => (prev && prev.key === key ? null : prev));
  };

  const focusProps = (kind: 'cascade' | 'direct') => ({
    onMouseEnter: () => setHoverFocus(kind),
    onMouseLeave: () => setHoverFocus((prev) => (prev === kind ? null : prev)),
    onFocus: () => setHoverFocus(kind),
    onBlur: () => setHoverFocus((prev) => (prev === kind ? null : prev)),
    onClick: () => setPinnedFocus((prev) => (prev === kind ? null : kind)),
  });

  const hint =
    activeFocus === 'direct' ? (
      <>
        <b>Прямой маршрут</b>: доступно {model.healthyDirect} из {model.direct.length} серверов · трафик идёт напрямую с
        выбранного узла, без Entry и Exit.
      </>
    ) : activeFocus === 'cascade' ? (
      model.gateUnknownCount > 0 ? (
        <>
          <b>Каскад</b>: gate недоступен — активный выход и состояние пула неизвестны.
        </>
      ) : !model.entries.some((e) => usablePultHealth(e.health)) ? (
        <>
          <b>Каскад</b>: недоступен — нет здорового Entry.
        </>
      ) : model.healthyExits === 0 ? (
        <>
          <b>Каскад</b>: недоступен — нет здорового Exit.
        </>
      ) : (
        <>
          <b>Каскад</b>: {model.healthyExits} из {model.exits.length} Exit здоровы
          {model.protocols.some((p) => p.degraded) ? ' · degraded' : ''} · активные выходы:{' '}
          {model.exits
            .filter((x) => x.activeProtos.length)
            .map((x) => `${x.name} (${x.activeProtos.map(protoShort).join(', ')})`)
            .join('; ')}
          .
        </>
      )
    ) : (
      <>
        Наведите на <b>сводку маршрута</b> — подсветится путь и побегут точки. Наведите на <b>сервер</b> — доступность,
        протоколы и идентификатор.
      </>
    );

  return (
    <div className="pult" ref={rootRef}>
      <div className="card" data-focus-kind={activeFocus ?? ''}>
        <div className="bar">
          <span className="eyebrow">AvariKeys · пульт маршрутов · admin</span>
          <span className="live">
            <i aria-hidden="true" />
            обновлено {model.observedAt ? formatDateTime(model.observedAt) : '—'}
          </span>
        </div>

        <div className="routes" role="group" aria-label="Статус маршрутов">
          <button
            type="button"
            className={`route${activeFocus === 'cascade' ? ' is-focus' : ''}`}
            data-focus="cascade"
            aria-pressed={activeFocus === 'cascade'}
            {...focusProps('cascade')}
          >
            <span className="route-top">
              <span className="route-name">Каскад</span>
              <span className={`badge st-${badgeClass(model.cascadeTone)}`}>
                <span className={`dot st-${badgeClass(model.cascadeTone)}`} />
                <span>{model.cascadeLabel}</span>
              </span>
            </span>
            <span className="route-sub">{model.cascadeSub}</span>
          </button>

          <button
            type="button"
            className={`route${activeFocus === 'direct' ? ' is-focus' : ''}`}
            data-focus="direct"
            aria-pressed={activeFocus === 'direct'}
            {...focusProps('direct')}
          >
            <span className="route-top">
              <span className="route-name">Прямой маршрут · Direct</span>
              <span className={`badge st-${model.directTone}`}>
                <span className={`dot st-${model.directTone}`} />
                <span>{model.directAvailable ? (model.directTone === 'warn' ? 'Частично доступен' : 'Доступен') : 'Недоступен'}</span>
              </span>
            </span>
            <span className="route-sub">
              {model.healthyDirect} из {model.direct.length} серверов доступны
            </span>
          </button>

          <div className="route route--static">
            <span className="route-top">
              <span className="route-name">Gate</span>
              <span className={`badge st-${model.gateTone}`}>
                <span className={`dot st-${model.gateTone}`} />
                <span>{model.gateLabel}</span>
              </span>
            </span>
            <span className="route-sub">{model.gateSub}</span>
          </div>
        </div>

        <div className="scene-scroll">
          <div className="scene" ref={sceneRef} data-focus={activeFocus ?? ''}>
            <div className="plx" aria-hidden="true">
              <div className="plx-grid" />
              <div className="plx-glow" />
              <svg className="plx-layer plx-layer--far" viewBox="0 0 1000 460" preserveAspectRatio="none">
                <path d="M120 80h8M124 76v8M820 140h8M824 136v8M300 360h8M304 356v8M720 340h8M724 336v8M520 70h8M524 66v8M880 260h8M884 256v8" stroke="#6EA8C4" strokeOpacity=".22" strokeWidth="1" fill="none" />
              </svg>
              <svg className="plx-layer plx-layer--near" viewBox="0 0 1000 460" preserveAspectRatio="none">
                <rect x="240" y="160" width="5" height="5" fill="none" stroke="#D9B96E" strokeOpacity=".2" transform="rotate(45 242.5 162.5)" />
                <rect x="700" y="90" width="5" height="5" fill="none" stroke="#D9B96E" strokeOpacity=".2" transform="rotate(45 702.5 92.5)" />
                <rect x="420" y="330" width="5" height="5" fill="none" stroke="#D9B96E" strokeOpacity=".2" transform="rotate(45 422.5 332.5)" />
                <rect x="860" y="390" width="5" height="5" fill="none" stroke="#D9B96E" strokeOpacity=".2" transform="rotate(45 862.5 392.5)" />
                <circle cx="180" cy="250" r="1.4" fill="#6EA8C4" fillOpacity=".22" />
                <circle cx="620" cy="300" r="1.4" fill="#6EA8C4" fillOpacity=".22" />
                <circle cx="910" cy="120" r="1.4" fill="#6EA8C4" fillOpacity=".22" />
              </svg>
            </div>
            <svg className="edge-layer" ref={svgRef} aria-hidden="true" />

            <div className="col col-direct">
              <div className="col-label">
                <span>Direct pool</span>
                <b>
                  {model.healthyDirect} из {model.direct.length}
                </b>
              </div>
              {model.direct.map((n) => (
                <div
                  key={n.id}
                  className={`node direct-node${nodeHealthClass(n.health)}`}
                  data-node={`direct-${n.id}`}
                  data-tip-server={`direct-${n.id}`}
                  onMouseEnter={() => showTip(`direct-${n.id}`, `direct-${n.id}`)}
                  onMouseLeave={() => hideTip(`direct-${n.id}`)}
                >
                  <span className="flag" aria-hidden="true">
                    <CountryFlag code={n.country} variant="sm" />
                  </span>
                  <span className="name">{n.name}</span>
                  <span className={`dot st-${healthClass(n.health)}`} aria-hidden="true" />
                </div>
              ))}
              {model.direct.length === 0 && <div className="node is-unk"><span className="name">Нет Direct-серверов</span></div>}
            </div>

            <div className="hub" data-node="hub">
              <div className={`hub-panel${activeFocus ? ' is-route' : ''}`}>
                <span className="hub-logo">
                  <img className="mark" src={markUrl} alt="" />
                </span>
                <strong>AvariKeys</strong>
                <small>Avari Server Gate</small>
                <span className={`hub-gate${model.gateUnknownCount > 0 ? ' is-warn' : ''}`}>
                  <span className={`dot st-${model.gateUnknownCount > 0 ? 'unk' : 'ok'}`} />
                  gate: {model.gateUnknownCount === 0 ? 'известен' : model.gateUnknownCount === model.protocols.length ? 'неизвестен' : `${model.gateUnknownCount} из ${model.protocols.length} ?`}
                </span>
              </div>
            </div>

            <div className="col col-cascade">
              <div className="col-label">
                <span>Каскадный сервер</span>
                <span className={`note${model.cascadeTone === 'bad' ? ' is-bad' : model.cascadeTone === 'warn' ? ' is-warn' : ''}`}>
                  {model.cascadeTone === 'bad' ? 'недоступен' : model.cascadeTone === 'warn' ? model.cascadeLabel : 'Entry · работает'}
                </span>
              </div>
              {model.entries.length ? (
                model.entries.map((e) => (
                  <div
                    key={e.id}
                    className={`node cascade-node${nodeHealthClass(e.health)}`}
                    data-node={entryKey(e.id)}
                    data-tip-server={entryKey(e.id)}
                    onMouseEnter={() => showTip(entryKey(e.id), entryKey(e.id))}
                    onMouseLeave={() => hideTip(entryKey(e.id))}
                  >
                    <span className="flag" aria-hidden="true">
                      <CountryFlag code={e.country} variant="sm" />
                    </span>
                    <span className="name">{e.name}</span>
                    <span className={`dot st-${healthClass(e.health)}`} aria-hidden="true" />
                  </div>
                ))
              ) : (
                <div className="node cascade-node is-unk">
                  <span className="name">Нет Entry</span>
                  <span className="dot st-unk" aria-hidden="true" />
                </div>
              )}
            </div>

            <div className="col col-exits">
              <div className="col-label">
                <span>Выходы</span>
                <b>
                  {model.gateUnknownCount === model.protocols.length && model.protocols.length > 0
                    ? 'gate ?'
                    : `${model.healthyExits} из ${model.exits.length}`}
                </b>
              </div>
              {model.exits.map((x) => {
                const isActive = x.activeProtos.length > 0;
                return (
                  <div
                    key={x.id}
                    className={`node exit-node${isActive ? ' is-active-exit' : ''}${nodeHealthClass(x.health)}`}
                    data-node={`exit-${x.id}`}
                    data-tip-server={`exit-${x.id}`}
                    onMouseEnter={() => showTip(`exit-${x.id}`, `exit-${x.id}`)}
                    onMouseLeave={() => hideTip(`exit-${x.id}`)}
                  >
                    <span className="flag" aria-hidden="true">
                      <CountryFlag code={x.country} variant="sm" />
                    </span>
                    <span className="name">{x.name}</span>
                    <span className={`dot st-${healthClass(x.health)}`} aria-hidden="true" />
                    <span className="active-chips">
                      {isActive ? (
                        x.activeProtos.map((p) => (
                          <span key={p} className={`active-chip${p === 'mieru' ? ' is-gold' : ''}`}>
                            {protoShort(p)}
                          </span>
                        ))
                      ) : (
                        <span className="reserve-tag">{model.gateUnknownCount > 0 ? 'gate ?' : 'резерв'}</span>
                      )}
                    </span>
                  </div>
                );
              })}
              {model.exits.length === 0 && <div className="node is-unk"><span className="name">Нет Exit в пуле</span></div>}
            </div>

            <div className="tip-layer">
              {tip && model.loaded && (
                <div
                  ref={tipRef}
                  className="tip"
                  dangerouslySetInnerHTML={{ __html: serverTipHtml(tip.key, model) }}
                />
              )}
            </div>
          </div>
        </div>

        <div className="hint">
          <span className="hint-dot" aria-hidden="true" />
          <span>{hint}</span>
        </div>
      </div>
    </div>
  );
}
