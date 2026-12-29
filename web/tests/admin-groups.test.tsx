import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, IDS, setupHarness } from './helpers';

describe('admin access groups', () => {
  it('creates a group, assigns servers and members, and hides admin-only servers', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/groups');

    expect(await screen.findByRole('heading', { name: 'Группы' })).toBeInTheDocument();
    expect(await screen.findByTestId('group-Базовый доступ')).toHaveTextContent('Серверы');
    await user.click(screen.getByRole('button', { name: 'Создать группу' }));

    const dialog = await screen.findByRole('dialog', { name: 'Новая группа' });
    await user.type(within(dialog).getByLabelText('Название'), 'Семья');
    expect(within(dialog).queryByRole('button', { name: 'Добавить сервер Mithlond' })).not.toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Добавить сервер Mirkwood' }));
    expect(within(dialog).getByRole('button', { name: 'Убрать сервер Mirkwood' })).toBeInTheDocument();
    await user.click(within(dialog).getByRole('tab', { name: /Участники/ }));
    await user.click(within(dialog).getByRole('button', { name: 'Добавить участника demo' }));
    await user.click(within(dialog).getByRole('button', { name: 'Сохранить группу' }));

    expect(await screen.findByText(/Группа «Семья» создана/)).toBeInTheDocument();
    const created = await screen.findByTestId('group-Семья');
    expect(created).toHaveTextContent('1 серверов');
    expect(created).toHaveTextContent('1 участников');
    const group = h.engine.state.accessGroups?.find((g) => g.name === 'Семья');
    expect(group?.node_ids).toEqual([IDS.mirkwood]);
    expect(group?.user_ids).toEqual([IDS.demo]);
  });
});
