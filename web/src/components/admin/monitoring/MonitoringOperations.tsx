import type { Operation } from '../../../api/types';
import { Badge, Icon } from '../../../ds/ui';
import { formatDateTime, shortId } from '../../../lib/format';
import { OP_STATUS_TONE, opTarget } from './model';

export function MonitoringOperations({ recentOps }: { recentOps: Operation[] }) {
  return (
              <section className="card ad-card" aria-labelledby="ad-ops-title">
                <div className="ad-card__head">
                  <h2 id="ad-ops-title">
                    <Icon name="terminal" />
                    Последние операции
                  </h2>
                  <a
                    className="btn btn--ghost btn--sm"
                    href="/admin/operations"
                    onClick={(e) => {
                      e.preventDefault();
                      window.history.pushState({}, '', '/admin/operations');
                      window.dispatchEvent(new PopStateEvent('popstate'));
                    }}
                  >
                    Все операции
                    <Icon name="arrow-right" className="icon--sm" />
                  </a>
                </div>
                <div className="table-wrap">
                  <table className="table table--compact">
                    <thead>
                      <tr>
                        <th>operation_id</th>
                        <th>Тип</th>
                        <th>Статус</th>
                        <th>Цель</th>
                        <th>Создана</th>
                      </tr>
                    </thead>
                    <tbody>
                      {recentOps.length === 0 && (
                        <tr>
                          <td colSpan={5} className="muted">
                            Операций пока нет.
                          </td>
                        </tr>
                      )}
                      {recentOps.map((op) => (
                        <tr key={op.operation_id}>
                          <td>
                            <code title={op.operation_id}>{shortId(op.operation_id, 8)}</code>
                          </td>
                          <td>{op.type}</td>
                          <td>
                            <Badge tone={OP_STATUS_TONE[op.status] ?? 'neutral'} dot>
                              {op.status}
                            </Badge>
                          </td>
                          <td className="mono xs">{opTarget(op)}</td>
                          <td className="mono xs">{formatDateTime(op.created_at)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </section>
  );
}
