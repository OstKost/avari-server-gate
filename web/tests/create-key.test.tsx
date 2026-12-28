import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, setupHarness } from './helpers';

describe('key creation sheet: quota awareness and profile name preview', () => {
  it('blocks creation when the total key quota is exhausted', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const demo = h.engine.state.users.find((u) => u.login === 'demo')!;
    demo.quota_override = { max_active_profiles: 1, max_per_protocol: 1 };
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await user.click(screen.getAllByRole('button', { name: 'Создать ключ' })[0]!);
    const dialog = await screen.findByRole('dialog', { name: 'Создать ключ' });

    expect(within(dialog).getByText(/Исчерпан общий лимит ключей/)).toBeInTheDocument();
    const submit = within(dialog).getByRole('button', { name: 'Создать ключ' });
    expect(submit).toBeDisabled();
    expect(within(dialog).getByText(/Использовано ключей:/)).toHaveTextContent(/из 1/);
  });

  it('shows a read-only profile name preview that follows title, protocol and route', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await user.click(screen.getAllByRole('button', { name: 'Создать ключ' })[0]!);
    const dialog = await screen.findByRole('dialog', { name: 'Создать ключ' });

    const preview = within(dialog).getByTestId('create-key-profile-name');
    expect(preview.textContent).toMatch(/^[a-z0-9]{2}-awg-d-pc\d{2}$/);
    expect(preview.textContent!.length).toBeLessThanOrEqual(15);
    await user.type(within(dialog).getByLabelText(/Название ключа/), 'Ноутбук');
    expect(preview.textContent).toMatch(/-d-lt\d{2}$/);
    await user.click(within(dialog).getByLabelText('Протокол'));
    await user.click(screen.getByRole('option', { name: /Hysteria 2/i }));
    expect(preview.textContent).toContain('-hy2-d-');
    expect(preview.textContent).toMatch(/-d-lt\d{2}$/);
    await user.click(within(dialog).getByRole('button', { name: 'Каскад' }));
    expect(preview.textContent).toContain('-hy2-c-lt');
    expect(within(dialog).queryByDisplayValue('Ноутбук')).toBeInTheDocument();
  });
});

describe('key creation sheet: server country flags', () => {
  it('shows a country flag for Bree and falls back to the known server country when API country is empty', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.engine.state.nodes.find((n) => n.slug === 'bree')!.country = '';
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await screen.findByText('Ноутбук');
    await user.click(screen.getAllByRole('button', { name: 'Создать ключ' })[0]!);
    const dialog = await screen.findByRole('dialog', { name: 'Создать ключ' });
    const breeChoice = within(dialog)
      .getAllByRole('radio')
      .find((el) => el.textContent?.includes('Bree'))!;
    expect(breeChoice).toHaveTextContent('Германия');
    const flag = breeChoice.querySelector('.country-flag') as HTMLElement;
    expect(flag).toHaveAttribute('data-country', 'DE');
    expect(flag.querySelector('svg')!.innerHTML).toContain('#DD0000');
    expect(flag.querySelector('svg')!.innerHTML).not.toContain('#0d3b4a');
  });
});
