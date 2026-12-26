import { useCallback, useEffect, useState } from 'react';
import type { CascadeOverviewResponse, Node } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { PultRoutes } from '../../components/admin/PultRoutes';
import { Btn, ErrorBanner, Spinner } from '../../ds/ui';

export function AdminPultPage() {
  const { api } = useAuth();
  const [nodes, setNodes] = useState<Node[]>([]);
  const [cascades, setCascades] = useState<CascadeOverviewResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const load = useCallback(async () => {
    setRefreshing(true);
    setError(null);
    const [nodesRes, cascadesRes] = await Promise.allSettled([api.adminListNodes(), api.adminGetCascades()]);
    if (nodesRes.status === 'fulfilled') setNodes(nodesRes.value.items);
    if (cascadesRes.status === 'fulfilled') setCascades(cascadesRes.value);
    const firstError = nodesRes.status === 'rejected' ? nodesRes : cascadesRes.status === 'rejected' ? cascadesRes : null;
    if (firstError && firstError.status === 'rejected') setError(firstError.reason);
    setLoading(false);
    setRefreshing(false);
  }, [api]);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <AdminLayout
      title="Пульт маршрутов"
      eyebrow="Админка / Маршруты"
      description="Компактный статус маршрутов и узлов без входящих профилей. Наведите на сводку маршрута, чтобы подсветить путь, или на сервер — чтобы увидеть доступность, протоколы и идентификатор."
      actions={
        <Btn variant="secondary" size="sm" icon="refresh" onClick={() => void load()} busy={refreshing}>
          Проверить
        </Btn>
      }
    >
      <div className="ad-pult">
        {error !== null && error !== undefined && <ErrorBanner error={error} title="Не удалось загрузить пульт маршрутов:" />}
        {loading && !cascades ? (
          <div style={{ display: 'grid', placeItems: 'center', minHeight: 260 }}>
            <Spinner label="Загружаем маршруты и узлы…" />
          </div>
        ) : (
          <PultRoutes nodes={nodes} cascades={cascades} />
        )}
      </div>
    </AdminLayout>
  );
}
