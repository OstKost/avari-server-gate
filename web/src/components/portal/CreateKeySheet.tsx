import { Dropdown } from '../../ds/Dropdown';
import { useEffect, useMemo, useState, type FormEvent } from 'react';
import type {
  AvailabilityResponse,
  CascadeMode,
  CreateProfileRequest,
  CreateProfileResponse,
  Profile,
  Protocol,
  QuotaSummary,
  Route,
} from '../../api/types';
import { Badge, Btn, Chip, CountryFlag, ErrorBanner, Icon, NoticeBox, Sheet } from '../../ds/ui';
import { serverArtSlug, serverArtStyle } from '../../lib/serverArt';
import { CASCADE_ROUTE, PROTOCOLS, PROTOCOL_ROUTES, ROUTES } from '../../generated/protocols';
import {
  DEVICES,
  PROTO_LABEL,
  PROTO_SHORT,
  guessDevice,
  nextProfileName,
  randomKeyTitleExample,
  randomKeyTitleSuggestions,
} from './names';
import { useSlidingIndicator } from '../../hooks/useSlidingIndicator';
import { nodeChoicesFor, protocolAvailability } from './usePortal';
import { countryName, nodeCountryCode } from '../../ds/flags';
import { canChooseCascadeModeForCreate, cascadeModeForCreate } from '../../lib/cascadeMode';
import { CascadeModePicker } from './CascadeModePicker';

const PROTO_LIST: Protocol[] = [...PROTOCOLS].reverse();
const DEFAULT_ROUTE: Route = ROUTES[0] ?? 'direct';

function routesForProtocol(protocol: Protocol): Route[] {
  return PROTOCOL_ROUTES[protocol] ?? [];
}

function routeTitle(route: Route): string {
  return route === CASCADE_ROUTE ? 'Каскад' : 'Прямой';
}

function protocolAvailable(availability: AvailabilityResponse | null, protocol: Protocol): boolean {
  const pa = protocolAvailability(availability, protocol);
  if (!pa) return false;
  return pa.direct.available || (!!pa.cascade && pa.cascade.available && pa.cascade.gate_state === 'known');
}

export function CreateKeySheet({
  open,
  onClose,
  availability,
  profiles,
  quota,
  onCreate,
  busy,
  error,
  initialTitle = '',
}: {
  open: boolean;
  onClose: () => void;
  availability: AvailabilityResponse | null;
  profiles: Profile[];
  quota?: QuotaSummary;
  onCreate: (body: CreateProfileRequest) => Promise<CreateProfileResponse>;
  busy: boolean;
  error: unknown;
  initialTitle?: string;
}) {
  const [title, setTitle] = useState(initialTitle);
  const [protocol, setProtocol] = useState<Protocol>('awg');
  const [route, setRoute] = useState<Route>(DEFAULT_ROUTE);
  const [cascadeMode, setCascadeMode] = useState<CascadeMode>('split');
  const [nodeId, setNodeId] = useState('');
  const [titleError, setTitleError] = useState<string | null>(null);
  const [titleExample, setTitleExample] = useState(() => randomKeyTitleExample());
  const [titleSuggestions, setTitleSuggestions] = useState<string[]>(() => randomKeyTitleSuggestions(4));
  const routeIndicator = useSlidingIndicator<HTMLDivElement>(route);

  const usedByProtocol = quota?.profiles_by_protocol;
  const protoFull = (p: Protocol) =>
    !!quota && (usedByProtocol?.[p] ?? 0) >= quota.max_per_protocol;
  const totalFull = !!quota && quota.active_profiles >= quota.max_active_profiles;
  const selectedProtoFull = protoFull(protocol);
  const quotaBlocked = totalFull || selectedProtoFull;

  useEffect(() => {
    if (!open) return;
    setTitle(initialTitle);
    setTitleError(null);
    const usable = PROTO_LIST.filter((p) => !protoFull(p) && protocolAvailable(availability, p));
    const fallback = PROTO_LIST.filter((p) => !protoFull(p));
    const initialProtocol: Protocol = usable[0] ?? fallback[0] ?? 'awg';
    setProtocol(initialProtocol);
    setRoute(routesForProtocol(initialProtocol)[0] ?? DEFAULT_ROUTE);
    setCascadeMode('split');
    setNodeId('');
    const example = randomKeyTitleExample();
    setTitleExample(example);
    setTitleSuggestions(randomKeyTitleSuggestions(4, example));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, initialTitle]);

  const choices = useMemo(() => nodeChoicesFor(availability, protocol, route), [availability, protocol, route]);
  const selectedNode = choices.find((n) => n.node_id === nodeId) ?? choices[0] ?? null;
  const countryOf = (n: { display_name: string; country: string }) => nodeCountryCode(n.country, n.display_name);
  const pa = protocolAvailability(availability, protocol);
  const routeOptions = routesForProtocol(protocol);
  const supportsCascade = routeOptions.includes(CASCADE_ROUTE);
  const directAvailable = !!pa?.direct.available;
  const cascadeAvailable = supportsCascade && !!pa?.cascade?.available && pa.cascade.gate_state === 'known';
  const cascadeModeAvailable = supportsCascade && canChooseCascadeModeForCreate(availability, protocol, route);
  const gateUnknown = supportsCascade && route === CASCADE_ROUTE && pa?.cascade?.gate_state === 'unknown';

  useEffect(() => {
    if (!choices.some((n) => n.node_id === nodeId)) setNodeId('');
  }, [choices, nodeId]);

  const previewName = useMemo(
    () =>
      nextProfileName(
        {
          serverName: selectedNode?.display_name ?? 'Auto',
          country: selectedNode ? countryOf(selectedNode) : 'XX',
          protocol,
          route,
          device: guessDevice(title),
        },
        profiles.map((p) => p.technical_name),
      ),
    [profiles, selectedNode, protocol, route, title],
  );

  const existingLabels = useMemo(
    () => new Set(profiles.map((p) => (p.label ?? '').trim().toLowerCase()).filter(Boolean)),
    [profiles],
  );
  const duplicate = title.trim() !== '' && existingLabels.has(title.trim().toLowerCase());

  const handleProtocolChange = (next: Protocol) => {
    const nextRoutes = routesForProtocol(next);
    if (!nextRoutes.includes(route)) {
      setRoute(nextRoutes[0] ?? DEFAULT_ROUTE);
    }
    setProtocol(next);
    setCascadeMode('split');
    setNodeId('');
  };

  const handleRouteChange = (next: Route) => {
    setRoute(next);
    setCascadeMode('split');
    setNodeId('');
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    let ok = true;
    if (!title.trim()) {
      setTitleError('Укажите название ключа.');
      ok = false;
    } else if ([...title.trim()].length > 64) {
      setTitleError('Название ключа — не длиннее 64 символов.');
      ok = false;
    } else setTitleError(null);
    if (!ok || busy || quotaBlocked) return;
    try {
      const mode = cascadeModeForCreate(availability, protocol, route, cascadeMode);
      await onCreate({
        protocol,
        route,
        ...(nodeId ? { node_id: nodeId } : {}),
        ...(mode ? { cascade_mode: mode } : {}),
        label: title.trim(),
      });
      onClose();
    } catch {
      // ошибка показывается из пропа error
    }
  };

  return (
    <Sheet
      open={open}
      onClose={onClose}
      title="Создать ключ"
      eyebrow="Новый профиль"
      subtitle="Выберите протокол, маршрут и сервер. Название ключа показывается в списке и используется для имени файла."
      variant="bottom"
      wide
      className="lk-create-sheet"
      footer={
        <>
          <Btn variant="ghost" onClick={onClose}>
            Отмена
          </Btn>
          <Btn
            variant="primary"
            type="submit"
            form="create-key-form"
            busy={busy}
            disabled={quotaBlocked}
            title={quotaBlocked ? 'Исчерпан лимит ключей' : undefined}
          >
            <Icon name="plus" className="icon--sm" />
            Создать ключ
          </Btn>
        </>
      }
    >
      <form className="form-grid lk-sheet-form" id="create-key-form" onSubmit={(e) => void handleSubmit(e)} noValidate>
        {quota && (
          <div className="row row--between row--wrap" aria-label="Лимит ключей">
            <span className="small muted">
              Использовано ключей: <strong>{quota.active_profiles}</strong> из {quota.max_active_profiles} · на
              протокол до {quota.max_per_protocol}
            </span>
            <span className="row row--wrap" style={{ gap: 6 }}>
              {PROTO_LIST.map((p) => (
                <Chip key={p} tone={protoFull(p) ? 'danger' : undefined}>
                  {PROTO_SHORT[p]}: {usedByProtocol?.[p] ?? 0}/{quota.max_per_protocol}
                </Chip>
              ))}
            </span>
          </div>
        )}

        <div className="field">
          <label className="field__label" htmlFor="create-key-title">
            Название ключа <span className="optional">до 64 символов</span>
          </label>
          <input
            className="input"
            id="create-key-title"
            name="title"
            type="text"
            placeholder={`Например, ${titleExample}`}
            maxLength={64}
            autoComplete="off"
            value={title}
            onChange={(e) => {
              setTitle(e.target.value);
              if (titleError) setTitleError(null);
            }}
            aria-describedby="create-key-title-hint create-key-title-error"
          />
          <p className="field__hint" id="create-key-title-hint">
            Любой текст — покажется заголовком в списке ключей. Например, «Ноутбук», «Телефон» или «Роутер».
          </p>
          <div className="name-suggest" aria-live="polite">
            <span className="name-suggest__label">Варианты</span>
            {titleSuggestions.map((suggestion) => (
              <button
                key={suggestion}
                type="button"
                className="name-suggest__chip"
                onClick={() => {
                  setTitle(suggestion);
                  if (titleError) setTitleError(null);
                }}
              >
                {suggestion}
              </button>
            ))}
          </div>
          {titleError && (
            <p className="field__error" id="create-key-title-error" role="alert">
              {titleError}
            </p>
          )}
          {duplicate && (
            <NoticeBox tone="warning" title="Ключ с таким названием уже есть" icon="alert" className="name-warning">
              Это не запрещено: ключи различаются по идентификатору. Но удобнее выбрать другое название.
            </NoticeBox>
          )}
        </div>

        <div className="form-row">
          <div className="field">
            <label className="field__label" htmlFor="create-key-protocol">
              Протокол
            </label>
            <Dropdown
              id="create-key-protocol"
              name="protocol"
              value={protocol}
              onValueChange={(value) => handleProtocolChange(value as Protocol)}
            >
              {PROTO_LIST.map((p) => {
                const ok = protocolAvailable(availability, p);
                const full = protoFull(p);
                return (
                  <option key={p} value={p} disabled={full}>
                    {PROTO_LABEL[p]} — {PROTO_SHORT[p]} ({full ? 'лимит исчерпан' : ok ? 'доступен' : 'нет доступа'})
                  </option>
                );
              })}
            </Dropdown>
            <p className="field__hint">Доступность протокола приходит из GET /v1/availability.</p>
          </div>
          <div className="field">
            <span className="field__label" id="create-key-route-label">
              Тип подключения
            </span>
            <div
              ref={routeIndicator.groupRef}
              className="segmented segmented--block has-sliding-indicator"
              role="group"
              aria-labelledby="create-key-route-label"
            >
              <span ref={routeIndicator.indicatorRef} className="ui-indicator" aria-hidden="true" />
              {routeOptions.map((option) => (
                <button
                  key={option}
                  className={`segmented__item${route === option ? ' is-active' : ''}`}
                  type="button"
                  aria-pressed={route === option}
                  onClick={() => handleRouteChange(option)}
                >
                  <Icon name={option === CASCADE_ROUTE ? 'route' : 'arrow-right'} className="icon--sm" />
                  {routeTitle(option)}
                </button>
              ))}
            </div>
            <p className="field__hint">
              {route !== CASCADE_ROUTE
                ? directAvailable
                  ? 'Прямой доступен'
                  : 'Прямой сейчас недоступен'
                : gateUnknown
                  ? 'Каскад: состояние Gate неизвестно'
                  : cascadeAvailable
                    ? pa?.cascade?.degraded
                      ? 'Каскад доступен в degraded-режиме (1 Exit)'
                      : 'Каскад доступен'
                    : 'Каскад недоступен'}
            </p>
          </div>
        </div>

        {cascadeModeAvailable && (
          <CascadeModePicker id="create-key-cascade-mode" value={cascadeMode} onChange={setCascadeMode} />
        )}

        {gateUnknown && (
          <NoticeBox tone="warning" title="Каскад: состояние неизвестно" icon="shield-alert">
            Gate недоступен — каскадный профиль сейчас создать нельзя. Прямой (Direct) профиль доступен.
            <div className="notice__actions">
              <Btn variant="secondary" size="sm" onClick={() => handleRouteChange(DEFAULT_ROUTE)}>
                Создать Direct
              </Btn>
            </div>
          </NoticeBox>
        )}
        {!gateUnknown && supportsCascade && route === CASCADE_ROUTE && !cascadeAvailable && pa && (
          <NoticeBox tone="warning" title="Каскад недоступен" icon="alert">
            {pa.cascade?.reason?.message ?? 'Нет здорового Entry или Exit.'}{' '}
            <span className="muted">Код: {pa.cascade?.reason?.code ?? 'CASCADE_UNAVAILABLE'}.</span> Можно создать прямой
            (Direct) профиль.
            <div className="notice__actions">
              <Btn variant="secondary" size="sm" onClick={() => handleRouteChange(DEFAULT_ROUTE)}>
                Создать Direct
              </Btn>
            </div>
          </NoticeBox>
        )}
        {!directAvailable && route !== CASCADE_ROUTE && pa && (
          <NoticeBox tone="warning" title="Direct недоступен" icon="alert">
            {pa.direct.reason?.message ?? 'Нет доступных узлов для выбранного протокола.'}
            {pa.direct.reason?.code ? <span className="muted"> Код: {pa.direct.reason.code}</span> : null}
          </NoticeBox>
        )}
        {route === CASCADE_ROUTE && cascadeAvailable && pa?.cascade && (
          <NoticeBox tone={pa.cascade.degraded ? 'warning' : 'gold'} title="Общий каскад" icon="route">
            {pa.cascade.degraded ? '1 Exit — резервный Exit недоступен. ' : ''}
            Entry: {pa.cascade.entry_nodes.map((n) => `${n.display_name} (${countryOf(n)})`).join(', ') || '—'}
            {pa.cascade.active_exit
              ? ` → активный Exit: ${pa.cascade.active_exit.display_name} (${countryOf(pa.cascade.active_exit)})`
              : ''}
            {pa.cascade.split_enabled ? ' · split-routing включён' : ''}
          </NoticeBox>
        )}

        <div className="field">
          <label className="field__label" htmlFor="create-key-node">
            Сервер
          </label>
          <select
            className="lk-sr-control"
            id="create-key-node"
            name="node"
            value={nodeId}
            onChange={(e) => setNodeId(e.target.value)}
            disabled={choices.length === 0}
            tabIndex={-1}
            aria-hidden="true"
          >
            <option value="">Автоматически (по политике CP)</option>
            {choices.map((n) => (
              <option key={n.node_id} value={n.node_id}>
                {n.display_name} · {countryName(countryOf(n))} — {n.health === 'healthy' ? 'доступен' : n.health === 'degraded' ? 'частично доступен' : n.health}
              </option>
            ))}
          </select>
          {choices.length === 0 ? (
            <p className="field__hint">Нет доступных узлов для выбранного протокола и маршрута.</p>
          ) : (
            <div className="lk-choice-grid" role="radiogroup" aria-label="Доступные серверы">
              <button
                type="button"
                role="radio"
                aria-checked={!nodeId}
                className={`lk-choice lk-choice--auto${!nodeId ? ' is-selected' : ''}`}
                onClick={() => setNodeId('')}
              >
                <span className="lk-choice__cc" aria-hidden="true">
                  <Icon name="route" className="icon--sm" />
                </span>
                <span className="lk-choice__body">
                  <strong>Автоматически</strong>
                  <span>по политике сервиса</span>
                </span>
                <span className="lk-choice__check" aria-hidden="true">
                  <Icon name="check" className="icon--sm" />
                </span>
              </button>
              {choices.map((n) => {
                const selected = !!nodeId && selectedNode?.node_id === n.node_id;
                return (
                  <button
                    key={n.node_id}
                    type="button"
                    role="radio"
                    aria-checked={selected}
                    className={`lk-choice${selected ? ' is-selected' : ''}`}
                    data-server-art={serverArtSlug(n.display_name) ?? undefined}
                    style={serverArtStyle(n.display_name)}
                    onClick={() => setNodeId(n.node_id)}
                  >
                    <span className="lk-choice__cc" aria-hidden="true">
                      <CountryFlag code={countryOf(n)} variant="sm" />
                    </span>
                    <span className="lk-choice__body">
                      <strong>{n.display_name}</strong>
                      <span>
                        {countryName(countryOf(n))} ·{' '}
                        {n.health === 'healthy' ? 'доступен' : n.health === 'degraded' ? 'частично доступен' : n.health === 'unhealthy' ? 'недоступен' : 'проверка'}
                      </span>
                    </span>
                    <span className="lk-choice__check" aria-hidden="true">
                      <Icon name="check" className="icon--sm" />
                    </span>
                  </button>
                );
              })}
            </div>
          )}
          <p className="field__hint">Можно доверить выбор сервису или закрепить конкретный сервер.</p>
        </div>

        <div className="field">
          <span className="field__label">Имя профиля</span>
          <code className="profile-name-input" data-testid="create-key-profile-name" style={{ display: 'block' }}>
            {previewName}
          </code>
          <p className="field__hint">
            Короткое имя для файла и импорта: узел, протокол, маршрут и устройство (по названию ключа), до 15
            ASCII-символов — совместимо с AmneziaWG на Android. Сохраняется в профиле автоматически.
          </p>
        </div>

        {quotaBlocked && (
          <NoticeBox
            tone="warning"
            title={totalFull ? 'Исчерпан общий лимит ключей' : `Исчерпан лимит протокола ${PROTO_SHORT[protocol]}`}
            icon="alert"
          >
            {totalFull
              ? `Активных ключей уже ${quota?.active_profiles} из ${quota?.max_active_profiles}. Отзовите ненужный ключ, затем создайте новый.`
              : `На протоколе ${PROTO_LABEL[protocol]} уже ${usedByProtocol?.[protocol] ?? 0} из ${quota?.max_per_protocol} ключей. Выберите другой протокол или отзовите существующий ключ.`}
          </NoticeBox>
        )}

        {error !== null && error !== undefined && <ErrorBanner error={error} title="Ключ не создан:" />}
        {!availability && (
          <NoticeBox tone="warning" title="Доступность не загружена" icon="alert">
            Не удалось получить GET /v1/availability — создание может вернуть ошибку. Попробуйте обновить страницу.
          </NoticeBox>
        )}
        <div className="row row--wrap">
          <Badge tone="info">{PROTO_LABEL[protocol]}</Badge>
          <Chip>{routeTitle(route)}</Chip>
          <Chip>{selectedNode ? `${selectedNode.display_name} · ${countryName(countryOf(selectedNode))}` : 'Автовыбор узла'}</Chip>
          <Chip>{DEVICES.find((d) => d.id === guessDevice(title))?.label.split(' — ')[0] ?? 'PC'}</Chip>
        </div>
      </form>
    </Sheet>
  );
}
