import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, IDS, setupHarness } from './helpers';

const originalCreateObjectURL = URL.createObjectURL;
const originalRevokeObjectURL = URL.revokeObjectURL;

afterEach(() => {
  URL.createObjectURL = originalCreateObjectURL;
  URL.revokeObjectURL = originalRevokeObjectURL;
});

function installDownloadCapture() {
  const blobs: Array<{ blob: Blob; name: string }> = [];
  let pendingName = '';
  URL.createObjectURL = vi.fn((blob: Blob) => {
    blobs.push({ blob, name: pendingName });
    return `blob:mock-${blobs.length}`;
  }) as typeof URL.createObjectURL;
  URL.revokeObjectURL = vi.fn() as typeof URL.revokeObjectURL;
  const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    pendingName = this.download;
    const last = blobs[blobs.length - 1];
    if (last) last.name = this.download;
    blobs[blobs.length - 1] = { blob: last?.blob ?? new Blob(), name: this.download };
  });
  return { blobs, clickSpy };
}

describe('profile secret modal: POST only, no-store, QR, downloads, cleanup', () => {
  it('requests secret via POST, renders QR and payload, downloads .conf and QR, clears on close and re-requests', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    const clipboardWrite = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: clipboardWrite }, configurable: true });
    const downloads = installDownloadCapture();

    h.renderApp(`/app/profiles/${IDS.profileLaptop}`);
    await screen.findByRole('heading', { name: 'Ноутбук' });
    expect(screen.queryByTestId('secret-payload')).not.toBeInTheDocument();

    h.mockFetch.calls.length = 0;
    await user.click(screen.getByRole('button', { name: 'Показать QR и скачать' }));

    // Секрет приходит через POST /v1/profiles/{id}/secret (без тела, без query/URL-секрета).
    const secretCall = h.mockFetch.calls.find((c) => c.path.includes('/secret'))!;
    expect(secretCall).toBeDefined();
    expect(secretCall.method).toBe('POST');
    expect(secretCall.path).toBe(`/v1/profiles/${IDS.profileLaptop}/secret`);
    expect(secretCall.body).toBeUndefined();
    expect(secretCall.headers.authorization).toMatch(/^Bearer /);
    expect(h.mockFetch.calls.filter((c) => c.method === 'GET' && c.path.includes('/secret'))).toHaveLength(0);

    const payload = await screen.findByTestId('secret-payload');
    expect(payload).toHaveTextContent('EXAMPLE_ONLY_NOT_A_REAL_SECRET');
    expect(await screen.findByAltText('QR-код профиля')).toBeInTheDocument();
    // В модалке показаны POST endpoint и Cache-Control: no-store
    const dialog = screen.getByRole('dialog', { name: 'QR и секрет профиля' });
    expect(within(dialog).getByText('no-store')).toBeInTheDocument();
    expect(within(dialog).getByText(new RegExp(`POST /v1/profiles/${IDS.profileLaptop}/secret`))).toBeInTheDocument();
    expect(within(dialog).getByTestId('awg-import-name-hint')).toHaveTextContent('br-awg-d-lt01.conf');

    // Секрет не попал в URL, storage и cookie
    expect(window.location.href).not.toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
    expect(document.cookie).not.toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');

    // Копирование
    await user.click(within(dialog).getByRole('button', { name: 'Копировать' }));
    expect(clipboardWrite).toHaveBeenCalledWith(expect.stringContaining('EXAMPLE_ONLY_NOT_A_REAL_SECRET'));
    expect(await within(dialog).findByRole('button', { name: 'Скопировано' })).toBeInTheDocument();

    // Скачивание .conf
    await user.click(within(dialog).getByRole('button', { name: 'Скачать .conf' }));
    expect(downloads.blobs).toHaveLength(1);
    expect(downloads.blobs[0]!.name).toMatch(/^br-awg-d-lt01\.conf$/);
    expect(await downloads.blobs[0]!.blob.text()).toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');
    await waitFor(() => expect(URL.revokeObjectURL).toHaveBeenCalled(), { timeout: 2500 });

    // Скачивание QR (SVG, self-hosted)
    await user.click(within(dialog).getByRole('button', { name: 'Скачать QR (SVG)' }));
    expect(downloads.blobs).toHaveLength(2);
    expect(downloads.blobs[1]!.name).toMatch(/-qr\.svg$/);
    expect(await downloads.blobs[1]!.blob.text()).toContain('<svg');

    // Закрытие очищает секрет из DOM и памяти
    await user.click(within(dialog).getByRole('button', { name: 'Скрыть секрет' }));
    await waitFor(() => expect(screen.queryByTestId('secret-payload')).not.toBeInTheDocument());
    expect(screen.queryByAltText('QR-код профиля')).not.toBeInTheDocument();
    expect(document.body.innerHTML).not.toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');

    // Повторное открытие снова запрашивает секрет у CP (не кэшируется на клиенте)
    const requestsBefore = h.mockFetch.calls.filter((c) => c.path.includes('/secret')).length;
    await user.click(screen.getByRole('button', { name: 'Показать QR и скачать' }));
    await screen.findByTestId('secret-payload');
    const requestsAfter = h.mockFetch.calls.filter((c) => c.path.includes('/secret')).length;
    expect(requestsAfter).toBe(requestsBefore + 1);

    // Закрытие по Escape тоже очищает секрет
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByTestId('secret-payload')).not.toBeInTheDocument());
    expect(document.body.innerHTML).not.toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');
  });

  it('handles 429 + Retry-After: shows wait time, disables retry, then succeeds after countdown', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.engine.failNext('secret', { status: 429, code: 'RATE_LIMITED', message: 'Too many requests', retryAfter: 1 });
    h.renderApp(`/app/profiles/${IDS.profileLaptop}`);
    await screen.findByRole('heading', { name: 'Ноутбук' });

    const button = screen.getByRole('button', { name: 'Показать QR и скачать' });
    await user.click(button);
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Слишком много запросов');
    expect(alert).toHaveTextContent('1 с');
    expect(screen.getByText('Повторить можно через 1 с.')).toBeInTheDocument();
    expect(screen.queryByTestId('secret-payload')).not.toBeInTheDocument();
    expect(button).toBeDisabled();

    await waitFor(() => expect(button).toBeEnabled(), { timeout: 3000 });
    await user.click(button);
    expect(await screen.findByTestId('secret-payload')).toHaveTextContent('EXAMPLE_ONLY_NOT_A_REAL_SECRET');
  });

  it('shows unavailable profile and disables secret request for offline node', async () => {
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp(`/app/profiles/${IDS.profileTablet}`);
    await screen.findByRole('heading', { name: 'Планшет' });
    expect(screen.getAllByText('не работает / сервер недоступен').length).toBeGreaterThan(0);
    expect(screen.getByText(/Профиль не работает \/ сервер недоступен/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Показать QR и скачать' })).toBeDisabled();
  });

  it('shows 503 NODE_UNAVAILABLE error from secret endpoint without revealing payload', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.engine.failNext('secret', { status: 503, code: 'NODE_UNAVAILABLE', message: 'Node is unavailable' });
    h.renderApp(`/app/profiles/${IDS.profileLaptop}`);
    await screen.findByRole('heading', { name: 'Ноутбук' });
    await user.click(screen.getByRole('button', { name: 'Показать QR и скачать' }));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Сервер недоступен');
    expect(alert).toHaveTextContent('Node is unavailable');
    expect(alert).toHaveAttribute('data-error-code', 'NODE_UNAVAILABLE');
    expect(screen.queryByTestId('secret-payload')).not.toBeInTheDocument();
  });
});
