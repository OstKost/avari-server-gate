import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, IDS, setupHarness } from './helpers';
import { serverArtFor, serverArtSlug, serverArtStyle } from '../src/lib/serverArt';
import { buildMockInitData } from '../src/lib/telegram';

describe('server art mapping', () => {
  it('resolves node display names and slugs to the bundled webp scenes', () => {
    expect(serverArtSlug('Mirkwood')).toBe('mirkwood');
    expect(serverArtSlug('Rivendell')).toBe('rivendell');
    expect(serverArtSlug('  bree ')).toBe('bree');
    expect(serverArtSlug('Moria')).toBe('moria-doors');
    expect(serverArtSlug('moria_doors')).toBe('moria-doors');
    expect(serverArtSlug('DolGuldur')).toBe('dolguldur');
    expect(serverArtFor('Mithlond')).toBeTruthy();
    expect(serverArtFor('Unknown Node')).toBeNull();
    expect((serverArtStyle('Bree') as Record<string, string> | undefined)?.['--server-art']).toContain('bree');
    expect(serverArtStyle('Unknown Node')).toBeUndefined();
  });
});

describe('cabinet server art', () => {
  it('shows matching server images on profile cards, server cards and server choice cards', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await screen.findByText('Ноутбук');

    const laptop = screen.getByTestId(`profile-${IDS.profileLaptop}`);
    expect(laptop).toHaveAttribute('data-server-art', 'bree');
    expect(laptop.style.getPropertyValue('--server-art')).toContain('bree');
    const tablet = screen.getByTestId(`profile-${IDS.profileTablet}`);
    expect(tablet).toHaveAttribute('data-server-art', 'isengard');

    await user.click(screen.getAllByRole('button', { name: 'Создать ключ' })[0]!);
    const dialog = await screen.findByRole('dialog', { name: 'Создать ключ' });
    const breeChoice = within(dialog)
      .getAllByRole('radio')
      .find((el) => el.textContent?.includes('Bree'))!;
    expect(breeChoice).toHaveAttribute('data-server-art', 'bree');
    await user.click(breeChoice);
    expect(breeChoice).toHaveAttribute('aria-checked', 'true');
    expect((within(dialog).getByLabelText('Сервер') as HTMLSelectElement).value).toBe(IDS.bree);

    await user.click(within(dialog).getByRole('button', { name: 'Отмена' }));
    await user.click(screen.getAllByRole('button', { name: 'Маршруты' })[0]!);
    await screen.findByRole('heading', { name: 'Маршруты' });
    const mirkwoodCard = screen.getByRole('heading', { name: 'Mirkwood' }).closest('article') as HTMLElement;
    expect(mirkwoodCard).toHaveAttribute('data-server-art', 'mirkwood');
    expect(mirkwoodCard.style.getPropertyValue('--server-art')).toContain('mirkwood');
  });
});


afterEach(() => {
  delete window.Telegram;
  vi.unstubAllGlobals();
});

describe('TMA and Admin server art', () => {
  it('shows server art on TMA hero, key rows, server rows and server sheet', async () => {
    const h = setupHarness();
    const raw = buildMockInitData('100000002', 'example_demo_tg');
    window.Telegram = {
      WebApp: { initData: raw, ready: () => {}, expand: () => {} } as unknown as NonNullable<typeof window.Telegram>['WebApp'],
    };
    h.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await screen.findByText('Ноутбук');
    const heroInner = document.querySelector('.tma-hero__inner') as HTMLElement;
    expect(heroInner).toHaveAttribute('data-server-art', 'bree');
    expect(heroInner.style.getPropertyValue('--server-art')).toContain('bree');
    expect(screen.getByTestId(`profile-${IDS.profileTablet}`)).toHaveAttribute('data-server-art', 'isengard');

    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: /Мониторинг/ }));
    await screen.findByRole('heading', { name: 'Мониторинг' });
    const isengardRow = (await screen.findAllByText('Isengard'))
      .map((el) => el.closest('button'))
      .find((el): el is HTMLButtonElement => el !== null)!;
    expect(isengardRow).toHaveAttribute('data-server-art', 'isengard');
    await user.click(isengardRow);
    const sheet = await screen.findByRole('dialog', { name: 'Isengard' });
    expect(sheet.className).toContain('tma-server-sheet');
    expect(sheet.style.getPropertyValue('--server-art')).toContain('isengard');
  });

  it('shows server art on admin node cards, cascade cards, monitoring issue cards and inspector', async () => {
    vi.stubGlobal('matchMedia', (media: string) => ({
      media, matches: false, addEventListener() {}, removeEventListener() {},
    }));
    const h = setupHarness();
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    const nodesView = h.renderApp('/admin/nodes');
    await screen.findByRole('heading', { name: 'Узлы и каскады' });
    const mirkwood = await screen.findByTestId('node-mirkwood');
    expect(mirkwood).toHaveAttribute('data-server-art', 'mirkwood');
    expect(mirkwood.style.getPropertyValue('--server-art')).toContain('mirkwood');
    expect(screen.getByTestId('node-isengard')).toHaveAttribute('data-server-art', 'isengard');
    expect(screen.queryByTestId('cascade-awg')).not.toBeInTheDocument();
    await userEvent.setup().click(screen.getByRole('link', { name: 'Каскады' }));
    expect(await screen.findByTestId('cascade-awg')).toHaveAttribute('data-server-art', 'bree');

    nodesView.unmount();
    const h2 = setupHarness();
    await h2.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h2.renderApp('/admin/monitoring');
    await screen.findByRole('heading', { name: 'Мониторинг кластера' });
    const issue = (await screen.findByText('Узел Isengard недоступен')).closest('article') as HTMLElement;
    expect(issue).toHaveAttribute('data-server-art', 'isengard');
    const capacity = (await screen.findByText(/Ёмкость Angmar/)).closest('article') as HTMLElement;
    expect(capacity).toHaveAttribute('data-server-art', 'angmar');
    await waitFor(() => expect(document.querySelector('.ad-inspector__entity')).toHaveAttribute('data-server-art', 'isengard'));
  });
});
