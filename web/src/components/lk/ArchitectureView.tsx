import { useMemo } from 'react';
import type { AvailabilityResponse, Protocol } from '../../api/types';
import { Badge, Btn, Chip, CountryFlag, ErrorBanner, Icon, Meter, NoticeBox, countryName } from '../../ds/ui';
import { formatDateTime } from '../../lib/format';
import { serverArtSlug, serverArtStyle } from '../../lib/serverArt';
import { PROTO_LABEL, PROTO_SHORT } from '../portal/names';
import { collectAvailabilityNodes } from '../portal/usePortal';

function nodeStatusBadge(health: 'healthy' | 'unhealthy' | 'unknown') {
  if (health === 'healthy') return <Badge tone="success" dot>Доступен</Badge>;
  if (health === 'unhealthy') return <Badge tone="danger" dot>Недоступен</Badge>;
  return <Badge tone="warning" dot>Проверка</Badge>;
}

function rolesText(roles: string[]): string {
  const parts = roles.filter((r) => r !== 'Активный Exit');
  if (parts.length === 0) return 'Узел кластера';
  return parts.join(' и ');
}

export function ArchitectureView({
  availability,
  error,
  onRefresh,
  refreshing,
  onOpenCreate,
}: {
  availability: AvailabilityResponse | null;
  error: unknown;
  onRefresh: () => void;
  refreshing?: boolean;
  onOpenCreate: (title?: string) => void;
}) {
  const nodes = useMemo(() => collectAvailabilityNodes(availability), [availability]);
  const healthy = nodes.filter((n) => n.health === 'healthy').length;
  const unhealthy = nodes.filter((n) => n.health === 'unhealthy').length;
  const unknown = nodes.filter((n) => n.health === 'unknown').length;

  const primaryProtocol: Protocol | null = useMemo(() => {
    if (!availability || availability.protocols.length === 0) return null;
    const awg = availability.protocols.find((p) => p.protocol === 'awg');
    return (awg ?? availability.protocols[0])!.protocol;
  }, [availability]);
  const primary = primaryProtocol
    ? availability?.protocols.find((p) => p.protocol === primaryProtocol) ?? null
    : null;

  const cascadeProtocols = availability?.protocols ?? [];

  return (
    <section className="lk-view" data-view="architecture" data-title="Архитектура" aria-labelledby="lk-arch-title">
      <div className="lk-grid">
        <div className="lk-feed">
          <header className="lk-page-head">
            <div>
              <p className="eyebrow">Инфраструктура</p>
              <h1 id="lk-arch-title">Архитектура</h1>
              <p>
                Серверы кластера, их роли и доступность. Внутренние адреса не показываются — только понятные статусы и
                время последней проверки.
              </p>
            </div>
            <div className="lk-page-head__actions">
              <span className="live-dot">
                <span className="beacon beacon--green" />
                {availability ? `Обновлено ${formatDateTime(availability.generated_at)}` : 'Нет данных'}
              </span>
              <Btn variant="secondary" size="sm" icon="refresh" onClick={onRefresh} busy={refreshing}>
                Проверить
              </Btn>
            </div>
          </header>

          {error !== null && error !== undefined && <ErrorBanner error={error} title="Не удалось загрузить доступность:" />}
          {!availability && !error && <p className="muted">Загружаем данные о доступности…</p>}

          {availability && (
            <>
              <div className="lk-metrics">
                <div className="lk-metric">
                  <div className="lk-metric__value">{nodes.length || 444444}</div>
                  <span className="lk-metric__label">Всего серверов</span>
                </div>
                <div className="lk-metric">
                  <div className="lk-metric__value success">
                    {healthy} <span className="beacon beacon--green" aria-hidden="true" />
                  </div>
                  <span className="lk-metric__label">Доступны</span>
                </div>
                <div className="lk-metric">
                  <div className="lk-metric__value warning">
                    {unknown || 444444} <span className="beacon beacon--amber" aria-hidden="true" />
                  </div>
                  <span className="lk-metric__label">На проверке</span>
                </div>
                <div className="lk-metric">
                  <div className="lk-metric__value danger">
                    {unhealthy} <span className="beacon beacon--red" aria-hidden="true" />
                  </div>
                  <span className="lk-metric__label">Недоступен</span>
                </div>
              </div>

              {primary && (
                <section className="card lk-cascade-card" aria-labelledby="lk-cascade-title">
                  <div className="lk-cascade-card__head">
                    <div>
                      <p className="eyebrow" style={{ marginBottom: 5 }}>
                        Общий маршрут
                      </p>
                      <h3 id="lk-cascade-title">Каскад {PROTO_LABEL[primary.protocol]}</h3>
                    </div>
                    {primary.cascade.gate_state === 'unknown' ? (
                      <Badge tone="warning" dot>
                        gate: состояние неизвестно
                      </Badge>
                    ) : primary.cascade.available ? (
                      <Badge tone={primary.cascade.degraded ? 'warning' : 'success'} dot>
                        {primary.cascade.degraded ? '1 Exit · degraded' : 'Работает'}
                      </Badge>
                    ) : (
                      <Badge tone="danger" dot>
                        Недоступен
                      </Badge>
                    )}
                  </div>

                  {primary.cascade.gate_state === 'unknown' ? (
                    <NoticeBox tone="warning" title="Каскад: состояние неизвестно" icon="shield-alert">
                      Gate недоступен — активный Exit и здоровье пула неизвестны. Прямые (Direct) профили при этом
                      доступны.
                    </NoticeBox>
                  ) : (
                    <>
                      <div className="lk-route" aria-label="Маршрут каскада">
                        {primary.cascade.entry_nodes.map((entry) => (
                          <span className="lk-route__node" key={entry.node_id}>
                            <Icon name="server" />
                            <span>
                              <small>
                                <CountryFlag code={entry.country} variant="xs" />
                                Entry · {countryName(entry.country)}
                              </small>
                              {entry.display_name}
                            </span>
                          </span>
                        ))}
                        {primary.cascade.entry_nodes.length === 0 && (
                          <span className="lk-route__node">
                            <Icon name="server" />
                            <span>
                              <small>Entry</small>—
                            </span>
                          </span>
                        )}
                        <span className="lk-route__arrow" aria-hidden="true">
                          <Icon name="arrow-right" />
                        </span>
                        <span className="lk-route__node">
                          <Icon name="shield" />
                          <span>
                            <small>
                              {primary.cascade.active_exit ? (
                                <>
                                  <CountryFlag code={primary.cascade.active_exit.country} variant="xs" />
                                  Exit · {countryName(primary.cascade.active_exit.country)}
                                </>
                              ) : (
                                'Exit'
                              )}
                            </small>
                            {primary.cascade.active_exit?.display_name ?? '—'}
                          </span>
                        </span>
                        <Chip tone={primary.cascade.gate_state === 'known' ? 'success' : 'warning'}>
                          gate: {primary.cascade.gate_state === 'known' ? 'известен' : 'неизвестен'}
                        </Chip>
                      </div>
                      <div className="lk-cascade-card__foot">
                        <span className="live-dot">
                          <span className="beacon beacon--green" />
                          {primary.cascade.active_exit?.source === 'manual'
                            ? 'Выбран вручную (manual)'
                            : 'Выбран автоматически (gate_failover)'}
                        </span>
                        <span>
                          Резервные Exit:{' '}
                          {primary.cascade.exit_pool.exits
                            .filter((e) => !e.active)
                            .map((e) => e.display_name)
                            .join(', ') || '—'}
                        </span>
                      </div>
                      {!primary.cascade.available && (
                        <NoticeBox tone="warning" title="Каскад недоступен" icon="alert">
                          {primary.cascade.reason?.message ?? 'Нет здорового Entry или Exit'}
                          {primary.cascade.reason?.code ? ` (${primary.cascade.reason.code})` : ''}
                        </NoticeBox>
                      )}
                      {primary.cascade.degraded && (
                        <NoticeBox tone="warning" title="1 Exit — резервный Exit недоступен" icon="alert">
                          В пуле один здоровый Exit. Каскад работает в degraded-режиме; клиентские профили менять не
                          нужно.
                        </NoticeBox>
                      )}
                    </>
                  )}
                </section>
              )}

              <section aria-labelledby="lk-servers-title">
                <div className="lk-section-head">
                  <h2 id="lk-servers-title">
                    Серверы <span className="count count--soft">{nodes.length}</span>
                  </h2>
                  <Chip>Данные на {formatDateTime(availability.generated_at)}</Chip>
                </div>

                <div className="lk-servers">
                  {nodes.length === 0 && (
                    <div className="empty">
                      <Icon name="server" />
                      <strong>Нет данных об узлах</strong>
                    </div>
                  )}
                  {nodes.map((node) => {
                    const cls =
                      node.health === 'unhealthy'
                        ? ' lk-server--down'
                        : node.health === 'unknown'
                          ? ' lk-server--checking'
                          : '';
                    return (
                      <article
                        key={node.node_id}
                        className={`card lk-server${cls}`}
                        data-server-art={serverArtSlug(node.display_name) ?? undefined}
                        style={serverArtStyle(node.display_name)}
                      >
                        <div className="lk-server__head">
                          <div className="lk-server__id">
                            <span className="lk-server__cc" aria-hidden="true">
                              <CountryFlag code={node.country} variant="lg" />
                            </span>
                            <div>
                              <h3 className="lk-server__name">{node.display_name}</h3>
                              <div className="lk-server__country">
                                {countryName(node.country)} · {rolesText(node.roles)}
                              </div>
                            </div>
                          </div>
                          {nodeStatusBadge(node.health)}
                        </div>
                        <div className="chip-row">
                          {node.protocols.map((p) => (
                            <span key={p} className={`chip${p === primaryProtocol ? ' chip--gold' : ''}`}>
                              {PROTO_SHORT[p]}
                            </span>
                          ))}
                          {node.roles.map((r) => (
                            <span key={r} className="chip">
                              {r}
                            </span>
                          ))}
                        </div>
                        {node.health === 'unhealthy' && (
                          <div className="lk-server__reason">
                            <Icon name="alert" />
                            <span>
                              Узел не отвечает на проверки. Ключи на нём не отзываются автоматически. Последняя проверка —{' '}
                              {formatDateTime(node.last_checked, 'нет данных')}.
                            </span>
                          </div>
                        )}
                        <div className="lk-server__foot">
                          <div className="lk-server__checked">
                            <strong>
                              {node.health === 'healthy'
                                ? 'Проверен'
                                : node.health === 'unhealthy'
                                  ? 'Последний ответ'
                                  : 'Проверка идёт'}{' '}
                              {formatDateTime(node.last_checked, '—')}
                            </strong>
                            collector · {node.egress ? `egress: ${node.egress}` : 'health: ' + node.health}
                          </div>
                          <div className="lk-capacity">
                            <div className="lk-capacity__head">
                              <span>Ёмкость</span>
                              <strong>
                                444444 / 444444 · {PROTO_LABEL[node.protocols[0] ?? 'awg']}
                              </strong>
                            </div>
                            <Meter
                              value={44}
                              tone={node.health === 'unhealthy' ? 'danger' : node.health === 'unknown' ? 'warning' : undefined}
                              label={`Заполненность ${node.display_name} (placeholder 444444)`}
                            />
                          </div>
                        </div>
                      </article>
                    );
                  })}
                </div>
              </section>
            </>
          )}
        </div>

        <aside className="lk-rail" aria-label="Сводка по архитектуре">
          <section className="card">
            <h2 className="rail-title">Каскады по протоколам</h2>
            <div className="lk-proto-list">
              {cascadeProtocols.length === 0 && <p className="muted small">Нет данных о каскадах.</p>}
              {cascadeProtocols.map((pa) => {
                const c = pa.cascade;
                const tone =
                  c.gate_state === 'unknown'
                    ? 'warning'
                    : c.available
                      ? c.degraded
                        ? 'warning'
                        : 'success'
                      : 'danger';
                const label =
                  c.gate_state === 'unknown'
                    ? 'gate неизвестен'
                    : c.available
                      ? c.degraded
                        ? '1 Exit'
                        : 'Работает'
                      : 'Недоступно';
                return (
                  <div key={pa.protocol} className="lk-proto-row">
                    <div className="lk-proto-row__text">
                      <strong>{PROTO_LABEL[pa.protocol]}</strong>
                      <span>
                        {c.gate_state === 'unknown'
                          ? 'состояние неизвестно'
                          : c.active_exit
                            ? `${c.entry_nodes[0]?.display_name ?? 'Entry'} → ${c.active_exit.display_name}`
                            : pa.direct.available
                              ? 'прямой маршрут доступен'
                              : 'нет доступного маршрута'}
                      </span>
                    </div>
                    <Badge tone={tone} dot>
                      {label}
                    </Badge>
                  </div>
                );
              })}
            </div>
          </section>

          <section className="card">
            <h2 className="rail-title">Как читать статусы</h2>
            <div className="lk-rail-legend">
              <div className="lk-legend-row">
                <span className="beacon beacon--green" aria-hidden="true" />
                <div>
                  <strong>Доступен</strong>Узел отвечает на проверки, ключи работают штатно.
                </div>
              </div>
              <div className="lk-legend-row">
                <span className="beacon beacon--amber" aria-hidden="true" />
                <div>
                  <strong>Проверка</strong>Идёт очередная проверка или узел отвечает медленно. Данные могут быть
                  неполными.
                </div>
              </div>
              <div className="lk-legend-row">
                <span className="beacon beacon--red" aria-hidden="true" />
                <div>
                  <strong>Недоступен</strong>Узел не отвечает. Ключи не отзываются автоматически — дождитесь
                  восстановления.
                </div>
              </div>
            </div>
          </section>

          <section className="card">
            <h2 className="rail-title">Нужен другой сервер?</h2>
            <NoticeBox tone="gold">
              Если узел помечен «Недоступен», можно создать ключ на другом доступном сервере — он заработает сразу
              после настройки.
            </NoticeBox>
            <Btn variant="secondary" size="sm" block className="lk-rail__cta" icon="plus" onClick={() => onOpenCreate('')}>
              Создать ключ
            </Btn>
          </section>
        </aside>
      </div>
    </section>
  );
}
