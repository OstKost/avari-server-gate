import type {
  AuditEvent,
  AWGSplitStatus,
  BootstrapProvisioning,
  CascadeMode,
  NodeDiagnostic,
  Operation,
  Passkey,
  Protocol,
  QuotaOverride,
  UserStatus,
} from '../src/api/types';
import { PROTOCOLS } from '../src/api/types';
import { guessDevice, nextProfileName } from '../src/components/portal/names';

/** Внутреннее состояние mock Control Plane. Все значения — фиктивные. */

export interface MockCapability {
  protocol: Protocol;
  direct: boolean;
  cascade_entry: boolean;
  cascade_exit: boolean;
  split_enabled: boolean;
  max_credentials: number;
  current_credentials: number;
}

export interface MockNode {
  node_id: string;
  ip?: string;
  billing_exclusive?: boolean;
  monthly_cost_lmt?: number;
  slug: string;
  display_name: string;
  country: string;
  enabled: boolean;
  admin_only: boolean;
  gate_reachable: boolean;
  health_state: 'healthy' | 'degraded' | 'unhealthy' | 'unknown';
  last_error_class: string | null;
  last_checked: string | null;
  egress_health: 'healthy' | 'unhealthy' | 'unknown';
  diagnostics?: NodeDiagnostic;
  capabilities: MockCapability[];
  revision: number;
  updated_at: string;
}

export interface MockUser {
  user_id: string;
  login: string;
  password: string;
  role: 'user' | 'admin';
  billing_role?: 'standard' | 'premium' | 'exclusive';
  status: UserStatus;
  telegram_user_id: string | null;
  telegram_username: string | null;
  telegram_linked_at: string | null;
  passkeys: Passkey[];
  quota_override: QuotaOverride | null;
  revision: number;
  created_at: string;
  updated_at: string;
  last_login_at: string | null;
}

export interface MockRegistration {
  registration_id: string;
  user_id: string;
  login: string;
  note: string | null;
  telegram_username: string | null;
  telegram_user_id: string | null;
  status: 'pending' | 'approved' | 'rejected';
  reason: string | null;
  decided_by: string | null;
  submitted_at: string;
  decided_at: string | null;
  bootstrap: BootstrapProvisioning;
}

export type MockBaseProfileStatus =
  | 'active'
  | 'provisioning'
  | 'rotation_pending'
  | 'revocation_pending'
  | 'revoked'
  | 'failed';

export interface MockProfile {
  profile_id: string;
  credential_id: string;
  user_id: string;
  label: string | null;
  technical_name: string;
  protocol: Protocol;
  route: 'direct' | 'cascade';
  cascade_mode?: CascadeMode;
  node_id: string;
  admin_only: boolean;
  base_status: MockBaseProfileStatus;
  revision: number;
  created_at: string;
  updated_at: string;
  last_observed_at: string | null;
}

export type MockOperationAction = 'create' | 'rotate' | 'revoke' | 'switch_cascade';

export interface MockOperation extends Operation {
  /** Внутренние поля mock, не отдаются в API. */
  _apply_at: number;
  _action: MockOperationAction;
  _target_node_id: string | null;
  _target_profile_id: string | null;
  _target_protocol: Protocol | null;
  _target_cascade_mode?: CascadeMode | null;
}

export interface MockSession {
  session_id: string;
  family_id: string;
  user_id: string;
  refresh_token: string;
  csrf_token: string;
  auth_time: number;
  created_at: number;
  expires_at: number;
  revoked: boolean;
  used_refresh_tokens: string[];
}

export interface MockAccessToken {
  token: string;
  user_id: string;
  session_id: string;
  auth_time: number;
  expires_at: number;
}

export interface MockChallenge {
  challenge_id: string;
  user_id: string | null;
  purpose: 'login' | 'register';
  expires_at: number;
  used: boolean;
}

export interface MockCode {
  code: string;
  purpose: 'telegram_link' | 'recovery';
  user_id: string;
  expires_at: number;
  used: boolean;
}

export interface MockCascadeState {
  active_node_id: string | null;
  source: 'gate_failover' | 'manual';
  revision: number;
  last_checked: string | null;
}

export interface MockAuditRecord extends AuditEvent {}

export interface MockBillingNotice {
  id: string;
  user_id: string;
  amount_lmt: number;
  status: 'new' | 'done' | 'dismissed';
  created_at: string;
  resolved_at: string | null;
  resolved_by: string;
  transaction_id: string;
}

export interface MockBillingState {
  requisites_text: string;
  profile_share_bps: number;
  server_share_bps: number;
  traffic_share_bps: number;
  markup_bps: number;
  balances: Record<string, number>;
  notices: MockBillingNotice[];
  transactions: Record<string, { id: string; kind: 'topup' | 'charge' | 'adjustment'; amount_lmt: number; period: string; charge_date: string; comment: string; created_at: string }[]>;
}

export interface MockNodeBilling {
  billing_exclusive?: boolean;
  monthly_cost_lmt?: number;
}

export interface MockAccessGroup {
  group_id: string;
  name: string;
  description: string;
  revision: number;
  node_ids: string[];
  user_ids: string[];
  created_at: string;
  updated_at: string;
}

export interface MockState {
  users: MockUser[];
  accessGroups?: MockAccessGroup[];
  billing?: MockBillingState;
  /** Накопленный трафик текущего периода по profile_id (байты). */
  usage?: Record<string, number>;
  registrations: MockRegistration[];
  profiles: MockProfile[];
  operations: MockOperation[];
  sessions: MockSession[];
  accessTokens: MockAccessToken[];
  challenges: MockChallenge[];
  codes: MockCode[];
  nodes: MockNode[];
  cascades: Record<Protocol, MockCascadeState>;
  split_statuses?: Record<string, AWGSplitStatus>;
  audit: MockAuditRecord[];
  gate_reachable: boolean;
  /** Gate capability awg_cascade_modes:1; false эмулирует старый Gate без режимов. */
  awg_cascade_modes?: boolean;
  sequence: number;
}

export const IDS = {
  admin: '0192f0a0-7b3c-7d4e-8f60-000000000101',
  demo: '0192f0a0-7b3c-7d4e-8f60-000000000102',
  demo2: '0192f0a0-7b3c-7d4e-8f60-000000000103',
  waiting: '0192f0a0-7b3c-7d4e-8f60-000000000104',
  rejected: '0192f0a0-7b3c-7d4e-8f60-000000000105',
  mirkwood: '0192f0a0-7b3c-7d4e-8f60-000000000201',
  bree: '0192f0a0-7b3c-7d4e-8f60-000000000202',
  narsil: '0192f0a0-7b3c-7d4e-8f60-000000000203',
  angmar: '0192f0a0-7b3c-7d4e-8f60-000000000204',
  isengard: '0192f0a0-7b3c-7d4e-8f60-000000000205',
  mithlond: '0192f0a0-7b3c-7d4e-8f60-000000000206',
  profileLaptop: '0192f0a0-7b3c-7d4e-8f60-000000000301',
  profilePhone: '0192f0a0-7b3c-7d4e-8f60-000000000302',
  profileRouter: '0192f0a0-7b3c-7d4e-8f60-000000000303',
  profileOldPc: '0192f0a0-7b3c-7d4e-8f60-000000000304',
  profileTablet: '0192f0a0-7b3c-7d4e-8f60-000000000305',
  profileAdmin: '0192f0a0-7b3c-7d4e-8f60-000000000306',
  registrationWaiting: '0192f0a0-7b3c-7d4e-8f60-000000000401',
  registrationRejected: '0192f0a0-7b3c-7d4e-8f60-000000000402',
  opCreateLaptop: '0192f0a0-7b3c-7d4e-8f60-000000000501',
  opCreatePhone: '0192f0a0-7b3c-7d4e-8f60-000000000502',
} as const;

export const EXAMPLE_PASSWORDS = {
  admin: 'EXAMPLE_ADMIN_PASS_123',
  demo: 'EXAMPLE_USER_PASS_123',
  demo2: 'EXAMPLE_USER2_PASS_123',
  waiting: 'EXAMPLE_WAITING_PASS_123',
  rejected: 'EXAMPLE_REJECTED_PASS_123',
} as const;

function cap(
  protocol: Protocol,
  flags: { direct?: boolean; entry?: boolean; exit?: boolean; split?: boolean; max?: number; current?: number },
): MockCapability {
  return {
    protocol,
    direct: flags.direct ?? false,
    cascade_entry: flags.entry ?? false,
    cascade_exit: flags.exit ?? false,
    split_enabled: flags.split ?? false,
    max_credentials: flags.max ?? 500,
    current_credentials: flags.current ?? 0,
  };
}

export function createInitialState(nowIso: string): MockState {
  const nodes: MockNode[] = [
    {
      node_id: IDS.mirkwood,
      slug: 'mirkwood',
      display_name: 'Mirkwood',
      country: 'RU',
      enabled: true,
      admin_only: false,
      gate_reachable: true,
      health_state: 'healthy',
      last_error_class: null,
      last_checked: nowIso,
      egress_health: 'healthy',
      capabilities: [
        cap('mieru', { direct: true, entry: true, exit: false, split: true, max: 500, current: 120 }),
        cap('hy2', { direct: true, entry: true, exit: false, split: true, max: 500, current: 86 }),
        cap('awg', { direct: true, entry: true, exit: false, split: true, max: 100, current: 24 }),
      ],
      revision: 1,
      updated_at: nowIso,
    },
    {
      node_id: IDS.bree,
      slug: 'bree',
      display_name: 'Bree',
      ip: '192.0.2.10',
      country: 'DE',
      enabled: true,
      admin_only: false,
      gate_reachable: true,
      health_state: 'healthy',
      last_error_class: null,
      last_checked: nowIso,
      egress_health: 'healthy',
      capabilities: [
        cap('mieru', { direct: true, exit: true, max: 500, current: 142 }),
        cap('hy2', { direct: true, exit: true, max: 500, current: 99 }),
        cap('awg', { direct: true, exit: true, max: 100, current: 31 }),
      ],
      revision: 1,
      updated_at: nowIso,
    },
    {
      node_id: IDS.narsil,
      slug: 'narsil',
      display_name: 'Narsil',
      country: 'NL',
      enabled: true,
      admin_only: false,
      gate_reachable: true,
      health_state: 'healthy',
      last_error_class: null,
      last_checked: nowIso,
      egress_health: 'healthy',
      capabilities: [
        cap('mieru', { direct: true, max: 500, current: 55 }),
        cap('hy2', { direct: true, max: 500, current: 40 }),
        cap('awg', { direct: true, max: 100, current: 18 }),
      ],
      revision: 1,
      updated_at: nowIso,
    },
    {
      node_id: IDS.angmar,
      slug: 'angmar',
      display_name: 'Angmar',
      country: 'FI',
      enabled: true,
      admin_only: false,
      gate_reachable: true,
      health_state: 'healthy',
      last_error_class: null,
      last_checked: nowIso,
      egress_health: 'healthy',
      capabilities: [
        // 410/500 = 82%: демонстрирует предупреждение о ёмкости в админке.
        cap('mieru', { direct: true, max: 500, current: 410 }),
        cap('hy2', { direct: true, max: 500, current: 61 }),
        cap('awg', { direct: true, max: 100, current: 44 }),
      ],
      revision: 1,
      updated_at: nowIso,
    },
    {
      node_id: IDS.isengard,
      slug: 'isengard',
      display_name: 'Isengard',
      country: 'DE',
      enabled: true,
      admin_only: false,
      gate_reachable: false,
      health_state: 'unhealthy',
      last_error_class: 'timeout',
      last_checked: nowIso,
      egress_health: 'unknown',
      diagnostics: {
        verdict: 'blocked',
        block_type: 'ip',
        summary: 'IP/порт недоступен со всех точек проверки (timeout/refused/reset), Gate недоступен',
        confidence: 'high',
        checked_at: nowIso,
        stale: false,
        effective_health: 'unhealthy',
        checks: [
          { vantage: 'ru-mts', vantage_kind: 'ru', layer: 'tcp', target: '198.51.100.13:28443', protocol: 'mieru', outcome: 'timeout', error_class: 'timeout', latency_ms: 1500, checked_at: nowIso },
          { vantage: 'global-fra', vantage_kind: 'global', layer: 'tcp', target: '198.51.100.13:28443', protocol: 'mieru', outcome: 'timeout', error_class: 'timeout', latency_ms: 1500, checked_at: nowIso },
          { vantage: 'control', vantage_kind: 'control', layer: 'gate', target: 'isengard.example.invalid', outcome: 'error', error_class: 'timeout', latency_ms: 0, checked_at: nowIso },
        ],
      },
      capabilities: [
        cap('mieru', { direct: true, exit: true, max: 500, current: 71 }),
        cap('hy2', { direct: true, exit: true, max: 500, current: 33 }),
        cap('awg', { direct: true, exit: true, max: 100, current: 19 }),
      ],
      revision: 1,
      updated_at: nowIso,
    },
    {
      node_id: IDS.mithlond,
      slug: 'mithlond',
      display_name: 'Mithlond',
      country: 'NL',
      enabled: true,
      admin_only: true,
      gate_reachable: true,
      health_state: 'healthy',
      last_error_class: null,
      last_checked: nowIso,
      egress_health: 'healthy',
      capabilities: [
        cap('hy2', { direct: true, max: 500, current: 3 }),
        cap('awg', { direct: true, max: 100, current: 2 }),
      ],
      revision: 1,
      updated_at: nowIso,
    },
  ];

  const passkey = (id: string, label: string, createdAt: string): Passkey => ({
    passkey_id: id,
    label,
    created_at: createdAt,
    last_used_at: null,
  });

  const users: MockUser[] = [
    {
      user_id: IDS.admin,
      login: 'admin',
      password: EXAMPLE_PASSWORDS.admin,
      role: 'admin',
      status: 'active',
      telegram_user_id: '100000001',
      telegram_username: 'example_admin_tg',
      telegram_linked_at: nowIso,
      passkeys: [passkey('0192f0a0-7b3c-7d4e-8f60-000000000601', 'YubiKey администратора', nowIso)],
      quota_override: null,
      revision: 2,
      created_at: nowIso,
      updated_at: nowIso,
      last_login_at: nowIso,
    },
    {
      user_id: IDS.demo,
      login: 'demo',
      password: EXAMPLE_PASSWORDS.demo,
      role: 'user',
      status: 'active',
      telegram_user_id: '100000002',
      telegram_username: 'example_demo_tg',
      telegram_linked_at: nowIso,
      passkeys: [passkey('0192f0a0-7b3c-7d4e-8f60-000000000602', 'Ноутбук (Touch ID)', nowIso)],
      quota_override: null,
      revision: 4,
      created_at: nowIso,
      updated_at: nowIso,
      last_login_at: nowIso,
    },
    {
      user_id: IDS.demo2,
      login: 'demo2',
      password: EXAMPLE_PASSWORDS.demo2,
      role: 'user',
      status: 'active',
      telegram_user_id: null,
      telegram_username: null,
      telegram_linked_at: null,
      passkeys: [],
      quota_override: null,
      revision: 1,
      created_at: nowIso,
      updated_at: nowIso,
      last_login_at: null,
    },
    {
      user_id: IDS.waiting,
      login: 'waiting_user',
      password: EXAMPLE_PASSWORDS.waiting,
      role: 'user',
      status: 'pending_approval',
      telegram_user_id: null,
      telegram_username: 'waiting_example_tg',
      telegram_linked_at: null,
      passkeys: [],
      quota_override: null,
      revision: 1,
      created_at: nowIso,
      updated_at: nowIso,
      last_login_at: null,
    },
    {
      user_id: IDS.rejected,
      login: 'rejected_user',
      password: EXAMPLE_PASSWORDS.rejected,
      role: 'user',
      status: 'rejected',
      telegram_user_id: null,
      telegram_username: null,
      telegram_linked_at: null,
      passkeys: [],
      quota_override: null,
      revision: 1,
      created_at: nowIso,
      updated_at: nowIso,
      last_login_at: null,
    },
  ];

  const reg = (
    id: string,
    userId: string,
    login: string,
    status: 'pending' | 'approved' | 'rejected',
    extra: Partial<MockRegistration> = {},
  ): MockRegistration => {
    const record: MockRegistration = {
      registration_id: id,
      user_id: userId,
      login,
      note: null,
      telegram_username: null,
      telegram_user_id: null,
      status,
      reason: null,
      decided_by: null,
      submitted_at: nowIso,
      decided_at: null,
      bootstrap: {
        // pending — bootstrap ещё не запускался; rejected отображается как failed
        // (решение по заявке); awaiting_node — только для одобренной без узла/профиля.
        status: status === 'pending' ? 'not_started' : status === 'rejected' ? 'failed' : 'awaiting_node',
        protocol: 'awg',
        route: 'direct',
        profile_id: null,
        node_id: null,
        node_display_name: null,
        country: null,
        operation_id: null,
        reason: null,
      },
      ...extra,
    };
    if (!extra.bootstrap) {
      record.bootstrap = {
        ...record.bootstrap,
        status: status === 'pending' ? 'not_started' : status === 'rejected' ? 'failed' : 'awaiting_node',
        reason:
          status === 'rejected'
            ? (typeof record.reason === 'string' ? record.reason : 'REGISTRATION_REJECTED')
            : null,
      };
    }
    return record;
  };

  const registrations: MockRegistration[] = [
    reg(IDS.registrationWaiting, IDS.waiting, 'waiting_user', 'pending', {
      note: 'Доступ для личного ноутбука (закрытая бета)',
      telegram_username: 'waiting_example_tg',
    }),
    reg(IDS.registrationRejected, IDS.rejected, 'rejected_user', 'rejected', {
      reason: 'Закрытая бета: лимит участников исчерпан',
      decided_by: IDS.admin,
      decided_at: nowIso,
    }),
  ];

  const createdTechNames: string[] = [];
  const baseProfile = (
    profile_id: string,
    credential_id: string,
    user_id: string,
    label: string,
    protocol: Protocol,
    route: 'direct' | 'cascade',
    node_id: string,
    base_status: MockBaseProfileStatus,
    revision: number,
    admin_only = false,
  ): MockProfile => {
    const node = nodes.find((n) => n.node_id === node_id);
    const technicalName = nextProfileName(
      {
        serverName: node?.display_name ?? 'Node',
        country: node?.country,
        protocol,
        route,
        device: guessDevice(label),
      },
      createdTechNames,
    );
    createdTechNames.push(technicalName);
    return {
      profile_id,
      credential_id,
      user_id,
      label,
      technical_name: technicalName,
      protocol,
      route,
      node_id,
      admin_only,
      base_status,
      revision,
      created_at: nowIso,
      updated_at: nowIso,
      last_observed_at: base_status === 'active' ? nowIso : null,
    };
  };

  const profiles: MockProfile[] = [
    baseProfile(
      IDS.profileLaptop,
      '0192f0a0-7b3c-7d4e-8f60-000000000701',
      IDS.demo,
      'Ноутбук',
      'awg',
      'direct',
      IDS.bree,
      'active',
      2,
    ),
    baseProfile(
      IDS.profilePhone,
      '0192f0a0-7b3c-7d4e-8f60-000000000702',
      IDS.demo,
      'Телефон',
      'mieru',
      'cascade',
      IDS.mirkwood,
      'active',
      1,
    ),
    baseProfile(
      IDS.profileRouter,
      '0192f0a0-7b3c-7d4e-8f60-000000000703',
      IDS.demo,
      'Роутер',
      'hy2',
      'direct',
      IDS.narsil,
      'active',
      3,
    ),
    baseProfile(
      IDS.profileOldPc,
      '0192f0a0-7b3c-7d4e-8f60-000000000704',
      IDS.demo,
      'Старый ПК',
      'hy2',
      'direct',
      IDS.angmar,
      'revoked',
      5,
    ),
    // Профиль на недоступном Isengard: остаётся в списке как unavailable.
    baseProfile(
      IDS.profileTablet,
      '0192f0a0-7b3c-7d4e-8f60-000000000705',
      IDS.demo,
      'Планшет',
      'hy2',
      'direct',
      IDS.isengard,
      'active',
      2,
    ),
    baseProfile(
      IDS.profileAdmin,
      '0192f0a0-7b3c-7d4e-8f60-000000000706',
      IDS.admin,
      'Админ-ключ Mithlond',
      'awg',
      'direct',
      IDS.mithlond,
      'active',
      1,
      true,
    ),
  ];

  const operations: MockOperation[] = [
    {
      operation_id: IDS.opCreateLaptop,
      type: 'create_profile',
      status: 'applied',
      user_id: IDS.demo,
      profile_id: IDS.profileLaptop,
      credential_id: '0192f0a0-7b3c-7d4e-8f60-000000000701',
      node_id: IDS.bree,
      protocol: 'awg',
      error: null,
      attempts: 1,
      created_at: nowIso,
      updated_at: nowIso,
      _apply_at: 0,
      _action: 'create',
      _target_node_id: IDS.bree,
      _target_profile_id: IDS.profileLaptop,
      _target_protocol: 'awg',
    },
    {
      operation_id: IDS.opCreatePhone,
      type: 'create_profile',
      status: 'applied',
      user_id: IDS.demo,
      profile_id: IDS.profilePhone,
      credential_id: '0192f0a0-7b3c-7d4e-8f60-000000000702',
      node_id: IDS.mirkwood,
      protocol: 'mieru',
      error: null,
      attempts: 1,
      created_at: nowIso,
      updated_at: nowIso,
      _apply_at: 0,
      _action: 'create',
      _target_node_id: IDS.mirkwood,
      _target_profile_id: IDS.profilePhone,
      _target_protocol: 'mieru',
    },
  ];

  const audit: MockAuditRecord[] = [
    {
      audit_id: '0192f0a0-7b3c-7d4e-8f60-000000000801',
      at: nowIso,
      actor: { user_id: IDS.admin, login: 'admin', role: 'admin' },
      action: 'registration.reject',
      target: { type: 'registration', id: IDS.registrationRejected },
      operation_id: null,
      result: 'success',
      request_id: 'req_example_0001',
      metadata: { reason: 'Закрытая бета: лимит участников исчерпан' },
    },
    {
      audit_id: '0192f0a0-7b3c-7d4e-8f60-000000000802',
      at: nowIso,
      actor: { user_id: IDS.demo, login: 'demo', role: 'user' },
      action: 'profile.create',
      target: { type: 'profile', id: IDS.profileLaptop },
      operation_id: IDS.opCreateLaptop,
      result: 'success',
      request_id: 'req_example_0002',
      metadata: { protocol: 'awg', route: 'direct', display_name: 'Bree' },
    },
  ];

  const cascades = Object.fromEntries(
    PROTOCOLS.map((protocol) => [
      protocol,
      { active_node_id: IDS.bree, source: 'gate_failover', revision: 1, last_checked: nowIso },
    ]),
  ) as Record<Protocol, MockCascadeState>;

  const accessGroups: MockAccessGroup[] = [{
    group_id: '0192f0a0-7b3c-7d4e-8f60-000000000401',
    name: 'Базовый доступ',
    description: 'Серверы по умолчанию до появления групп.',
    revision: 1,
    node_ids: nodes.filter((n) => !n.admin_only).map((n) => n.node_id),
    user_ids: users.filter((u) => u.role === 'user').map((u) => u.user_id),
    created_at: nowIso,
    updated_at: nowIso,
  }];
  return {
    users,
    accessGroups,
    registrations,
    profiles,
    operations,
    sessions: [],
    accessTokens: [],
    challenges: [],
    codes: [],
    nodes,
    cascades,
    audit,
    usage: {
      [IDS.profileLaptop]: 268435456, // 256 МиБ
      [IDS.profilePhone]: 536870912, // 512 МиБ
      [IDS.profileRouter]: 268435456, // 256 МиБ
      [IDS.profileTablet]: 0,
      [IDS.profileOldPc]: 0,
      [IDS.profileAdmin]: 268435456,
    },
    billing: {
      requisites_text: 'СБП по номеру: +7 (900) 000-00-00\nПолучатель: EXAMPLE_ACCOUNT\nКомментарий: логин в приложении',
      profile_share_bps: 3750,
      server_share_bps: 3750,
      traffic_share_bps: 2500,
      markup_bps: 5000,
      balances: { [IDS.admin]: 0, [IDS.demo]: 320, [IDS.demo2]: 0, [IDS.waiting]: 0, [IDS.rejected]: 0 },
      notices: [],
      transactions: {
        [IDS.demo]: [
          {
            id: '0192f0a0-7b3c-7d4e-8f60-000000090001',
            kind: 'topup', amount_lmt: 500, period: '', charge_date: '',
            comment: 'Перевод СБП', created_at: nowIso,
          },
          {
            id: '0192f0a0-7b3c-7d4e-8f60-000000090002',
            kind: 'charge', amount_lmt: -12, period: nowIso.slice(0, 7), charge_date: nowIso.slice(0, 10),
            comment: 'Ежедневное списание', created_at: nowIso,
          },
        ],
      },
    },
    gate_reachable: true,
    awg_cascade_modes: true,
    sequence: 1000,
  };
}
