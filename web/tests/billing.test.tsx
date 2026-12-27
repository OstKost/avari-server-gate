import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, IDS, setupHarness } from './helpers';

describe('billing «Лимит» user cabinet', () => {
  it('shows balance, approximate factors, requisites and sends one-tap payment notice', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Привет, demo' });
    await user.click(screen.getAllByRole('button', { name: 'Оплата' })[0]!);

    await screen.findByRole('heading', { name: 'Баланс и оплата' });
    expect(await screen.findByTestId('billing-balance')).toHaveTextContent('320');
    expect(await screen.findByTestId('sidebar-balance')).toHaveTextContent('320');
    expect(document.body.textContent).not.toContain('444444');
    expect(screen.getByTestId('billing-requisites')).toHaveTextContent('СБП по номеру');
    expect(screen.getByText('Из чего складывается расчёт')).toBeInTheDocument();
    expect(screen.getByText('Ваши профили с трафиком')).toBeInTheDocument();
    expect(document.body.textContent).not.toMatch(/37[.,]5\s*%|markup|наценк/i);

    await user.type(screen.getByLabelText(/Сумма пополнения/), '250');
    await user.click(screen.getByRole('button', { name: 'Я пополнил' }));

    expect(await screen.findByText(/Сообщение о пополнении отправлено/)).toBeInTheDocument();
    await waitFor(() => expect(h.engine.state.billing?.notices.length).toBe(1));
    expect(h.engine.state.billing?.notices[0]?.amount_lmt).toBe(250);
    expect(h.engine.state.billing?.notices[0]?.user_id).toBe(IDS.demo);
  });
});

describe('admin billing page', () => {
  it('confirms payment notice, tops up a user and saves settings', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.engine.state.billing?.notices.push({
      id: '0192f0a0-7b3c-7d4e-8f60-000000090099',
      user_id: IDS.demo,
      amount_lmt: 150,
      status: 'new',
      created_at: new Date().toISOString(),
      resolved_at: null,
      resolved_by: '',
      transaction_id: '',
    });
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/billing');
    await screen.findByRole('heading', { name: 'Биллинг «Лимит»' });
    expect(await screen.findByText(/150 Ł/)).toBeInTheDocument();
    const noticeSection = screen.getByText('Сообщения о пополнении').closest('section') as HTMLElement;
    await user.click(within(noticeSection).getByRole('button', { name: 'Зачислить' }));
    await waitFor(() => expect(h.engine.state.billing?.balances[IDS.demo]).toBe(470));

    // Per-user topup & role via sheet.
    const row = screen.getByText('demo', { selector: 'strong' }).closest('tr') as HTMLElement;
    await user.click(within(row).getByRole('button', { name: 'Баланс и тариф' }));
    const sheet = await screen.findByRole('dialog', { name: /Баланс и тариф: demo/ });
    await user.type(within(sheet).getByLabelText(/Пополнить баланс/), '30');
    await user.click(within(sheet).getByRole('button', { name: 'Пополнить' }));
    await waitFor(() => expect(h.engine.state.billing?.balances[IDS.demo]).toBe(500));
    const closeButtons = within(sheet).getAllByRole('button', { name: 'Закрыть' });
    await user.click(closeButtons[closeButtons.length - 1]!);
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());

    // Save requisites + formula.
    const textarea = screen.getByLabelText(/Текст реквизитов/);
    await user.clear(textarea);
    await user.type(textarea, 'Новые реквизиты');
    await user.click(screen.getByRole('button', { name: 'Сохранить настройки' }));
    await waitFor(() => expect(h.engine.state.billing?.requisites_text).toBe('Новые реквизиты'));
  });
});
