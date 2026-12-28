import { Icon } from '../ds/ui';
import { Link } from '../lib/router';

export function AdminAreaNav({
  current,
  onNavigate,
}: {
  current: 'cabinet' | 'admin';
  onNavigate: () => void;
}) {
  return (
    <nav className="segmented segmented--block admin-area-nav" aria-label="Кабинет и администрирование">
      <Link
        to="/app"
        className={`segmented__item${current === 'cabinet' ? ' is-active' : ''}`}
        aria-current={current === 'cabinet' ? 'true' : undefined}
        onClick={onNavigate}
      >
        <Icon name="user" />
        Кабинет
      </Link>
      <Link
        to="/admin/monitoring"
        className={`segmented__item${current === 'admin' ? ' is-active' : ''}`}
        aria-current={current === 'admin' ? 'true' : undefined}
        onClick={onNavigate}
      >
        <Icon name="shield" />
        Админка
      </Link>
    </nav>
  );
}

export function AdminAreaLink({ current }: { current: 'cabinet' | 'admin' }) {
  const inCabinet = current === 'cabinet';
  return (
    <Link
      to={inCabinet ? '/admin/monitoring' : '/app'}
      className="btn btn--secondary btn--sm admin-area-link"
    >
      {inCabinet ? 'Админка' : 'Кабинет'}
    </Link>
  );
}
