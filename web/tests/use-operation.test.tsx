import { act, renderHook, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Api } from '../src/api/endpoints';
import type { Operation, OperationStatus } from '../src/api/types';
import { useOperationPolling } from '../src/hooks/useOperation';

function makeOperation(status: OperationStatus): Operation {
  return {
    operation_id: 'op-unknown',
    type: 'create_profile',
    status,
    attempts: 1,
    created_at: '2026-12-29T10:00:00Z',
    updated_at: '2026-12-29T10:00:00Z',
  } as unknown as Operation;
}

describe('useOperationPolling', () => {
  it('stops after an unknown status instead of polling forever', async () => {
    const getOperation = vi.fn().mockResolvedValue(makeOperation('unknown'));
    const api = { getOperation } as unknown as Api;
    const onDone = vi.fn();

    const { result } = renderHook(() => useOperationPolling(api, 10));
    act(() => {
      result.current.track('op-unknown', onDone);
    });

    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
    expect(result.current.pending).toBe(false);
    expect(onDone.mock.calls[0]?.[0]).toMatchObject({ status: 'unknown' });

    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(getOperation).toHaveBeenCalledTimes(1);
  });

  it('still stops polling after applied', async () => {
    const getOperation = vi.fn().mockResolvedValue(makeOperation('applied'));
    const api = { getOperation } as unknown as Api;
    const onDone = vi.fn();

    const { result } = renderHook(() => useOperationPolling(api, 10));
    act(() => {
      result.current.track('op-applied', onDone);
    });

    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
    expect(result.current.pending).toBe(false);
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(getOperation).toHaveBeenCalledTimes(1);
  });
});
