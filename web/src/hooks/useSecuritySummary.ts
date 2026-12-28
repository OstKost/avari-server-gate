import { useCallback, useEffect, useRef, useState } from 'react';
import { useAuth } from '../auth/AuthContext';

export type SecurityResourceStatus = 'loading' | 'ready' | 'error';

export interface SecuritySummary {
  passkeys: number | null;
  mcpActive: number | null;
  mcpRevoked: number | null;
  passkeysStatus: SecurityResourceStatus;
  mcpStatus: SecurityResourceStatus;
  reload: () => Promise<void>;
}

const listeners = new Set<() => void>();

/** Просит все смонтированные сводки перечитать Passkey и MCP-токены после изменения. */
export function notifySecurityChanged(): void {
  for (const listener of listeners) listener();
}

export function passkeySummaryText(count: number): string {
  if (count === 0) return 'Не настроены';
  return `Настроено: ${count}`;
}

export function mcpSummaryText(active: number, revoked: number): string {
  if (active === 0 && revoked === 0) return 'Токенов пока нет';
  return `Активных токенов: ${active} · отозвано: ${revoked}`;
}

/** Реальные счётчики Passkey и MCP-токенов из существующих пользовательских API. */
export function useSecuritySummary(enabled = true): SecuritySummary {
  const { api } = useAuth();
  const [passkeys, setPasskeys] = useState<number | null>(null);
  const [mcp, setMcp] = useState<{ active: number; revoked: number } | null>(null);
  const [passkeysStatus, setPasskeysStatus] = useState<SecurityResourceStatus>('loading');
  const [mcpStatus, setMcpStatus] = useState<SecurityResourceStatus>('loading');
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const load = useCallback(async () => {
    setPasskeysStatus('loading');
    setMcpStatus('loading');
    const [passkeysRes, tokensRes] = await Promise.allSettled([api.listMyPasskeys(), api.listMcpTokens()]);
    if (!mountedRef.current) return;

    if (passkeysRes.status === 'fulfilled') {
      setPasskeys(passkeysRes.value.items.length);
      setPasskeysStatus('ready');
    } else {
      setPasskeys(null);
      setPasskeysStatus('error');
    }

    if (tokensRes.status === 'fulfilled') {
      setMcp({
        active: tokensRes.value.items.filter((token) => token.active).length,
        revoked: tokensRes.value.items.filter((token) => token.revoked_at !== null).length,
      });
      setMcpStatus('ready');
    } else {
      setMcp(null);
      setMcpStatus('error');
    }
  }, [api]);

  useEffect(() => {
    if (!enabled) return;
    void load();
    listeners.add(load);
    return () => {
      listeners.delete(load);
    };
  }, [enabled, load]);

  return {
    passkeys,
    mcpActive: mcp?.active ?? null,
    mcpRevoked: mcp?.revoked ?? null,
    passkeysStatus,
    mcpStatus,
    reload: load,
  };
}
