import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, setupHarness } from './helpers';

describe('web Security page: passkeys and Telegram linking', () => {
  it('adds and deletes passkeys via WebAuthn options/verify; unlinks Telegram', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app/security');
    await screen.findByRole('heading', { name: 'Безопасность аккаунта' });

    await screen.findByText('Ноутбук (Touch ID)');
    const initialItems = screen.getAllByRole('listitem').length;
    h.mockFetch.calls.length = 0;
    await user.type(screen.getByLabelText('Название нового passkey'), 'Новый ключ');
    await user.click(screen.getByRole('button', { name: 'Добавить passkey' }));

    expect(await screen.findByText('Новый ключ')).toBeInTheDocument();
    const optionsCall = h.mockFetch.calls.find((c) => c.path === '/v1/auth/passkey/register/options')!;
    expect(optionsCall.method).toBe('POST');
    expect(optionsCall.headers.authorization).toMatch(/^Bearer /);
    expect(JSON.parse(optionsCall.body!)).toEqual({ label: 'Новый ключ' });
    const verifyCall = h.mockFetch.calls.find((c) => c.path === '/v1/auth/passkey/register/verify')!;
    const verifyBody = JSON.parse(verifyCall.body!);
    expect(verifyBody.challenge_id).toBeTruthy();
    expect(verifyBody.credential.type).toBe('public-key');
    expect(verifyBody.label).toBe('Новый ключ');
    expect(screen.getAllByRole('listitem').length).toBe(initialItems + 1);

    // Удаление passkey с подтверждением
    const newRow = screen.getByText('Новый ключ').closest('li') as HTMLElement;
    await user.click(within(newRow).getByRole('button', { name: 'Удалить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Удалить passkey?' });
    await user.click(within(dialog).getByRole('button', { name: 'Удалить' }));
    await waitFor(() => expect(screen.queryByText('Новый ключ')).not.toBeInTheDocument());
    expect(h.engine.state.users.find((u) => u.login === 'demo')!.passkeys).toHaveLength(initialItems);

    // Отвязка Telegram с подтверждением (DELETE с Idempotency-Key)
    expect(screen.getByText(/100000002/)).toBeInTheDocument();
    h.mockFetch.calls.length = 0;
    await user.click(screen.getByRole('button', { name: 'Отвязать Telegram' }));
    const unlinkDialog = await screen.findByRole('dialog', { name: 'Отвязать Telegram?' });
    await user.click(within(unlinkDialog).getByRole('button', { name: 'Отвязать' }));
    await waitFor(() => expect(screen.getByText('не привязан')).toBeInTheDocument());
    const unlinkCall = h.mockFetch.calls.find((c) => c.path === '/v1/me/telegram')!;
    expect(unlinkCall.method).toBe('DELETE');
    expect(unlinkCall.headers['idempotency-key']).toBeTruthy();
    expect(h.engine.state.users.find((u) => u.login === 'demo')!.telegram_user_id).toBeNull();
  });

  it('toggles availability notifications for a linked Telegram account', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app/security');
    await screen.findByRole('heading', { name: 'Безопасность аккаунта' });
    await screen.findByText('Включены: сообщения о недоступности и восстановлении серверов.');
    h.mockFetch.calls.length = 0;
    await user.click(screen.getByRole('button', { name: 'Отключить' }));
    await screen.findByText('Отключены: сообщения о доступности серверов не отправляются.');
    const patchCall = h.mockFetch.calls.find((c) => c.path === '/v1/me/availability-notifications')!;
    expect(patchCall.method).toBe('PATCH');
    expect(JSON.parse(patchCall.body!)).toEqual({ enabled: false });
    await user.click(screen.getByRole('button', { name: 'Включить' }));
    await screen.findByText('Включены: сообщения о недоступности и восстановлении серверов.');
  });

  it('shows real security summary and refreshes the passkey count after deletion', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.engine.seedMcpToken('demo', 'Claude Code');
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });

    const securitySection = screen.getByText('Безопасность').closest('section') as HTMLElement;
    await waitFor(() => expect(securitySection).toHaveTextContent('Настроено: 1'));
    expect(securitySection).toHaveTextContent('Активных токенов: 1 · отозвано: 0');
    expect(securitySection.textContent).not.toContain('444444');
    expect(securitySection.textContent).not.toMatch(/lorem/i);

    await user.click(screen.getAllByRole('button', { name: 'Профиль и безопасность' })[0]!);
    const dialog = await screen.findByRole('dialog', { name: 'Профиль и безопасность' });
    const passkeyRow = (await within(dialog).findByText('Ноутбук (Touch ID)')).closest('li') as HTMLElement;
    await user.click(within(passkeyRow).getByRole('button', { name: 'Удалить' }));
    const confirm = await screen.findByRole('dialog', { name: 'Удалить passkey?' });
    await user.click(within(confirm).getByRole('button', { name: 'Удалить' }));
    await waitFor(() => expect(within(dialog).queryByText('Ноутбук (Touch ID)')).not.toBeInTheDocument());

    await user.click(within(dialog).getByRole('button', { name: 'Готово' }));
    await waitFor(() => expect(securitySection).toHaveTextContent('Не настроены'));
  });
});
