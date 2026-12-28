import { describe, expect, it } from 'vitest';
import { fireEvent, screen } from '@testing-library/react';
import { EXAMPLE_PASSWORDS, setupHarness } from './helpers';

describe('admin pult (/admin/pult)', () => {
  it('renders compact route statuses without RuNet and shows server details on hover', async () => {
    const h = setupHarness();
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/pult');

    expect(await screen.findByRole('heading', { name: 'Пульт маршрутов' })).toBeInTheDocument();
    const cascadeBtn = await screen.findByRole('button', { name: /Каскад/ });
    expect(cascadeBtn).toHaveTextContent(/протокол/);
    expect(screen.getByRole('button', { name: /Прямой маршрут/ })).toBeInTheDocument();
    expect(screen.getByText('Gate')).toBeInTheDocument();
    expect(screen.queryByText(/РуНет/)).toBeNull();
    // Верхняя сводка компактная: не перечисляет все серверы и протоколы
    expect(cascadeBtn.querySelectorAll('.route-sub')).toHaveLength(1);

    fireEvent.mouseEnter(cascadeBtn);
    expect(document.querySelector('.pult .hint')?.textContent).toContain('Каскад');
    expect(cascadeBtn.className).toContain('is-focus');

    const directBtn = screen.getByRole('button', { name: /Прямой маршрут/ });
    fireEvent.mouseEnter(directBtn);
    expect(document.querySelector('.pult .hint')?.textContent).toContain('Прямой маршрут');
    fireEvent.mouseLeave(directBtn);

    const scene = document.querySelector('.pult .scene')!;
    const activePaths = () => scene.querySelectorAll('.flow-path.is-active');
    const gate = screen.getByRole('button', { name: /Gate/ });
    fireEvent.mouseEnter(gate);
    expect(scene.querySelector('[data-node="hub"]')).toHaveClass('is-route');
    expect(activePaths().length).toBeGreaterThan(1);
    fireEvent.mouseLeave(gate);

    const directNode = scene.querySelector<HTMLElement>('.direct-node.is-ok')!;
    fireEvent.focus(directNode);
    expect(directNode).toHaveClass('is-picked', 'is-route');
    expect(activePaths()).toHaveLength(1);
    expect(activePaths()[0]).toHaveAttribute('d', expect.stringContaining(' C '));
    fireEvent.blur(directNode);
    expect(scene).not.toHaveClass('has-focus');

    const entryNode = document.querySelector('[data-node^="cascade-"]') as HTMLElement;
    expect(entryNode).not.toBeNull();
    fireEvent.mouseEnter(entryNode);
    const tip = document.querySelector('.pult .tip') as HTMLElement;
    expect(tip).not.toBeNull();
    expect(tip.textContent).toContain('Entry · каскадный сервер');
    expect(tip.textContent).toContain('Протоколы');
    expect(tip.textContent).toContain('ID');
    expect(entryNode).toHaveClass('is-picked-cascade', 'is-route');
    expect(activePaths().length).toBeGreaterThanOrEqual(1);
    fireEvent.mouseLeave(entryNode);

    const exitNode = document.querySelector('[data-node^="exit-"]') as HTMLElement;
    expect(exitNode).not.toBeNull();
    fireEvent.mouseEnter(exitNode);
    const exitTip = document.querySelector('.pult .tip') as HTMLElement;
    expect(exitTip.textContent).toContain('Exit');
    expect(exitTip.textContent).toContain('egress');
    expect(exitNode).toHaveClass('is-picked-cascade', 'is-route');
    expect(entryNode).toHaveClass('is-route');
    expect(activePaths()).toHaveLength(2);
    expect(scene.querySelector('.edge-group.is-muted')).not.toBeNull();
    fireEvent.mouseLeave(exitNode);
    expect(activePaths()).toHaveLength(0);
  });
});
