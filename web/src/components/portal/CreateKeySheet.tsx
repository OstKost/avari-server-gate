import { useEffect, useMemo, useState, type FormEvent } from 'react';
import type {
  AvailabilityResponse,
  CreateProfileRequest,
  CreateProfileResponse,
  Profile,
  Protocol,
  Route,
} from '../../api/types';
import { Badge, Btn, Chip, CountryFlag, ErrorBanner, Icon, NoticeBox, Sheet } from '../../ds/ui';
import { serverArtSlug, serverArtStyle } from '../../lib/serverArt';
import {
  DEVICES,
  PROTO_LABEL,
  PROTO_SHORT,
  buildProfileName,
  deviceIconLabel,
  randomKeyTitleExample,
  randomKeyTitleSuggestions,
  suggestProfileNames,
  type DeviceId,
} from './names';
import { useSlidingIndicator } from '../../hooks/useSlidingIndicator';
import { profileTechnicalName } from './SecretSheet';
import { nodeChoicesFor, protocolAvailability } from './usePortal';
import { countryName } from '../../ds/flags';

const PROTO_LIST: Protocol[] = ['awg', 'hy2', 'mieru'];

function profileNameFor(
  availability: AvailabilityResponse | null,
  protocol: Protocol,
  route: Route,
  nodeId: string,
  device: DeviceId,
): string {
  const choices = nodeChoicesFor(availability, protocol, route);
  const node = choices.find((n) => n.node_id === nodeId) ?? choices[0] ?? null;
  return buildProfileName({
    serverName: node?.display_name ?? 'Auto',
    country: node?.country ?? 'XX',
    protocol,
    route,
    device,
  });
}

export function CreateKeySheet({
  open,
  onClose,
  availability,
  profiles,
  onCreate,
  busy,
  error,
  initialTitle = '',
}: {
  open: boolean;
  onClose: () => void;
  availability: AvailabilityResponse | null;
  profiles: Profile[];
  onCreate: (body: CreateProfileRequest) => Promise<CreateProfileResponse>;
  busy: boolean;
  error: unknown;
  initialTitle?: string;
}) {
  const [title, setTitle] = useState(initialTitle);
  const [protocol, setProtocol] = useState<Protocol>('awg');
  const [route, setRoute] = useState<Route>('direct');
  const [nodeId, setNodeId] = useState('');
  const [device, setDevice] = useState<DeviceId>('phone');
  const [name, setName] = useState('');
  const [nameEdited, setNameEdited] = useState(false);
  const [titleError, setTitleError] = useState<string | null>(null);
  const [nameError, setNameError] = useState<string | null>(null);
  const [titleExample, setTitleExample] = useState(() => randomKeyTitleExample());
  const [titleSuggestions, setTitleSuggestions] = useState<string[]>(() => randomKeyTitleSuggestions(4));
  const routeIndicator = useSlidingIndicator<HTMLDivElement>(route);

  const existingNames = useMemo(() => {
    const list: string[] = [];
    for (const p of profiles) {
      list.push(profileTechnicalName(p));
      if (p.label) list.push(p.label);
    }
    return list;
  }, [profiles]);

  useEffect(() => {
    if (!open) return;
    setTitle(initialTitle);
    setTitleError(null);
    setNameError(null);
    const initialProtocol: Protocol =
      PROTO_LIST.find((p) => {
        const pa = protocolAvailability(availability, p);
        return pa?.direct.available || (pa?.cascade.available && pa.cascade.gate_state === 'known');
      }) ?? 'awg';
    setProtocol(initialProtocol);
    setRoute('direct');
    setNodeId('');
    setDevice('phone');
    setNameEdited(false);
    setName(profileNameFor(availability, initialProtocol, 'direct', '', 'phone'));
    const example = randomKeyTitleExample();
    setTitleExample(example);
    setTitleSuggestions(randomKeyTitleSuggestions(4, example));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, initialTitle]);

  const choices = useMemo(() => nodeChoicesFor(availability, protocol, route), [availability, protocol, route]);
  const selectedNode = choices.find((n) => n.node_id === nodeId) ?? choices[0] ?? null;
  const pa = protocolAvailability(availability, protocol);
  const directAvailable = !!pa?.direct.available;
  const cascadeAvailable = !!pa?.cascade.available && pa.cascade.gate_state === 'known';
  const gateUnknown = route === 'cascade' && pa?.cascade.gate_state === 'unknown';

  const autoName = profileNameFor(availability, protocol, route, nodeId, device);

  useEffect(() => {
    if (nameEdited) return;
    setName(autoName);
  }, [autoName, nameEdited]);

  useEffect(() => {
    if (!choices.some((n) => n.node_id === nodeId)) setNodeId('');
  }, [choices, nodeId]);

  const duplicate = useMemo(
    () => existingNames.some((n) => n.trim().toLowerCase() === name.trim().toLowerCase()),
    [existingNames, name],
  );

  const suggestions = useMemo(
    () =>
      suggestProfileNames(
        {
          serverName: selectedNode?.display_name ?? 'Auto',
          country: selectedNode?.country ?? 'XX',
          protocol,
          route,
          device,
        },
        existingNames,
        name,
      ),
    [existingNames, name, protocol, route, selectedNode, device],
  );

  const syncName = (next: { protocol: Protocol; route: Route; nodeId: string; device: DeviceId }) => {
    setName(profileNameFor(availability, next.protocol, next.route, next.nodeId, next.device));
    setNameEdited(false);
    setNameError(null);
  };

  const handleProtocolChange = (next: Protocol) => {
    setProtocol(next);
    setNodeId('');
    syncName({ protocol: next, route, nodeId: '', device });
  };

  const handleRouteChange = (next: Route) => {
    setRoute(next);
    setNodeId('');
    syncName({ protocol, route: next, nodeId: '', device });
  };

  const handleNodeChange = (next: string) => {
    setNodeId(next);
    syncName({ protocol, route, nodeId: next, device });
  };

  const handleDeviceChange = (next: DeviceId) => {
    setDevice(next);
    syncName({ protocol, route, nodeId, device: next });
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    let ok = true;
    if (!title.trim()) {
      setTitleError('Укажите название ключа.');
      ok = false;
    } else setTitleError(null);
    if (!name.trim()) {
      setNameError('Укажите имя профиля.');
      ok = false;
    } else setNameError(null);
    if (!ok || busy) return;
    try {
      await onCreate({
        protocol,
        route,
        ...(nodeId ? { node_id: nodeId } : {}),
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
      subtitle="Название ключа — для списка; имя профиля собирается из выбранных параметров."
      variant="bottom"
      wide
      className="lk-create-sheet"
      footer={
        <>
          <Btn variant="ghost" onClick={onClose}>
            Отмена
          </Btn>
          <Btn variant="primary" type="submit" form="create-key-form" busy={busy}>
            <Icon name="plus" className="icon--sm" />
            Создать ключ
          </Btn>
        </>
      }
    >
      <form className="form-grid lk-sheet-form" id="create-key-form" onSubmit={(e) => void handleSubmit(e)} noValidate>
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
            Любой текст — покажется заголовком в списке ключей. Можно выбрать один из случайных вариантов.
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
        </div>

        <div className="field">
          <label className="field__label" htmlFor="create-key-node">
            Сервер
          </label>
          <select
            className="lk-sr-control"
            id="create-key-node"
            name="node"
            value={nodeId}
            onChange={(e) => handleNodeChange(e.target.value)}
            disabled={choices.length === 0}
            tabIndex={-1}
            aria-hidden="true"
          >
            <option value="">Автоматически (по политике CP)</option>
            {choices.map((n) => (
              <option key={n.node_id} value={n.node_id}>
                {n.display_name} · {countryName(n.country)} — {n.health === 'healthy' ? 'доступен' : n.health}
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
                onClick={() => handleNodeChange('')}
              >
                <span className="lk-choice__cc" aria-hidden="true">
                  <Icon name="route" className="icon--sm" />
                </span>
                <span className="lk-choice__body">
                  <strong>Автоматически</strong>
                  <span>по политике Control Plane</span>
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
                    onClick={() => handleNodeChange(n.node_id)}
                  >
                    <span className="lk-choice__cc" aria-hidden="true">
                      <CountryFlag code={n.country} variant="sm" />
                    </span>
                    <span className="lk-choice__body">
                      <strong>{n.display_name}</strong>
                      <span>
                        {countryName(n.country)} ·{' '}
                        {n.health === 'healthy' ? 'доступен' : n.health === 'unhealthy' ? 'недоступен' : 'проверка'}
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
          <p className="field__hint">Доступные узлы для выбранного протокола и маршрута.</p>
        </div>

        <div className="form-row">
          <div className="field">
            <label className="field__label" htmlFor="create-key-protocol">
              Протокол
            </label>
            <div className="select-wrap">
              <select
                className="select"
                id="create-key-protocol"
                name="protocol"
                value={protocol}
                onChange={(e) => handleProtocolChange(e.target.value as Protocol)}
              >
                {PROTO_LIST.map((p) => {
                  const pPa = protocolAvailability(availability, p);
                  const ok = pPa?.direct.available || (pPa?.cascade.available && pPa.cascade.gate_state === 'known');
                  return (
                    <option key={p} value={p}>
                      {PROTO_LABEL[p]} — {PROTO_SHORT[p]} ({ok ? 'доступен' : 'нет доступа'})
                    </option>
                  );
                })}
              </select>
            </div>
            <p className="field__hint">Доступность протокола приходит из GET /v1/availability.</p>
          </div>
          <div className="field">
            <label className="field__label" htmlFor="create-key-device">
              Тип устройства
            </label>
            <div className="select-wrap">
              <select
                className="select"
                id="create-key-device"
                name="device"
                value={device}
                onChange={(e) => handleDeviceChange(e.target.value as DeviceId)}
              >
                {DEVICES.map((d) => (
                  <option key={d.id} value={d.id}>
                    {d.label}
                  </option>
                ))}
              </select>
            </div>
            <p className="field__hint">Постфикс имени: Phone, Laptop, PC, Tablet, Router или TV.</p>
          </div>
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
            <button
              className={`segmented__item${route === 'direct' ? ' is-active' : ''}`}
              type="button"
              aria-pressed={route === 'direct'}
              onClick={() => handleRouteChange('direct')}
            >
              <Icon name="arrow-right" className="icon--sm" />
              Прямой
            </button>
            <button
              className={`segmented__item${route === 'cascade' ? ' is-active' : ''}`}
              type="button"
              aria-pressed={route === 'cascade'}
              onClick={() => handleRouteChange('cascade')}
            >
              <Icon name="route" className="icon--sm" />
              Каскад
            </button>
          </div>
          <p className="field__hint">
            {route === 'direct'
              ? directAvailable
                ? 'Прямой доступен'
                : 'Прямой сейчас недоступен'
              : gateUnknown
                ? 'Каскад: состояние Gate неизвестно'
                : cascadeAvailable
                  ? pa?.cascade.degraded
                    ? 'Каскад доступен в degraded-режиме (1 Exit)'
                    : 'Каскад доступен'
                  : 'Каскад недоступен'}
          </p>
        </div>

        {gateUnknown && (
          <NoticeBox tone="warning" title="Каскад: состояние неизвестно" icon="shield-alert">
            Gate недоступен — каскадный профиль сейчас создать нельзя. Прямой (Direct) профиль доступен.
            <div className="notice__actions">
              <Btn variant="secondary" size="sm" onClick={() => handleRouteChange('direct')}>
                Создать Direct
              </Btn>
            </div>
          </NoticeBox>
        )}
        {!gateUnknown && route === 'cascade' && !cascadeAvailable && pa && (
          <NoticeBox tone="warning" title="Каскад недоступен" icon="alert">
            {pa.cascade.reason?.message ?? 'Нет здорового Entry или Exit.'}{' '}
            <span className="muted">Код: {pa.cascade.reason?.code ?? 'CASCADE_UNAVAILABLE'}.</span> Можно создать прямой
            (Direct) профиль.
            <div className="notice__actions">
              <Btn variant="secondary" size="sm" onClick={() => handleRouteChange('direct')}>
                Создать Direct
              </Btn>
            </div>
          </NoticeBox>
        )}
        {!directAvailable && route === 'direct' && pa && (
          <NoticeBox tone="warning" title="Direct недоступен" icon="alert">
            {pa.direct.reason?.message ?? 'Нет доступных узлов для выбранного протокола.'}
            {pa.direct.reason?.code ? <span className="muted"> Код: {pa.direct.reason.code}</span> : null}
          </NoticeBox>
        )}
        {route === 'cascade' && cascadeAvailable && pa && (
          <NoticeBox tone={pa.cascade.degraded ? 'warning' : 'gold'} title="Общий каскад" icon="route">
            {pa.cascade.degraded ? '1 Exit — резервный Exit недоступен. ' : ''}
            Entry: {pa.cascade.entry_nodes.map((n) => `${n.display_name} (${n.country})`).join(', ') || '—'}
            {pa.cascade.active_exit
              ? ` → активный Exit: ${pa.cascade.active_exit.display_name} (${pa.cascade.active_exit.country})`
              : ''}
            {pa.cascade.split_enabled ? ' · split-routing включён' : ''}
          </NoticeBox>
        )}

        <div className="field">
          <label className="field__label" htmlFor="create-key-name">
            Имя профиля <span className="optional">техническое · редактируемое</span>
          </label>
          <input
            className="input profile-name-input"
            id="create-key-name"
            name="profileName"
            type="text"
            value={name}
            maxLength={80}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => {
              setName(e.target.value);
              setNameEdited(true);
              if (nameError) setNameError(null);
            }}
            aria-describedby="create-key-name-hint create-key-name-error"
          />
          <p className="field__hint" id="create-key-name-hint">
            Формируется автоматически: Сервер-Страна-Протокол-Тип-Устройство · например{' '}
            <span className="gold">Angmar-NL-Hy2-Direct-Phone</span>. Используется в комментарии и имени файла
            конфигурации.
          </p>
          {nameError && (
            <p className="field__error" id="create-key-name-error" role="alert">
              {nameError}
            </p>
          )}
        </div>

        {duplicate && (
          <NoticeBox tone="warning" title="Такое имя уже используется" icon="alert" className="name-warning">
            Профиль с этим именем уже есть. Дубль разрешён API — или выберите похожее имя из подсказок.
          </NoticeBox>
        )}
        {suggestions.length > 0 && (
          <div className="name-suggest" aria-live="polite">
            <span className="name-suggest__label">Похожие имена</span>
            {suggestions.map((s) => (
              <button
                key={s}
                type="button"
                className="name-suggest__chip"
                onClick={() => {
                  setName(s);
                  setNameEdited(true);
                }}
              >
                {s}
              </button>
            ))}
          </div>
        )}

        {error !== null && error !== undefined && <ErrorBanner error={error} title="Ключ не создан:" />}
        {!availability && (
          <NoticeBox tone="warning" title="Доступность не загружена" icon="alert">
            Не удалось получить GET /v1/availability — создание может вернуть ошибку. Попробуйте обновить страницу.
          </NoticeBox>
        )}
        <div className="row row--wrap">
          <Badge tone="info">{PROTO_LABEL[protocol]}</Badge>
          <Chip>{route === 'cascade' ? 'Каскад' : 'Прямой'}</Chip>
          <Chip>{selectedNode ? `${selectedNode.display_name} · ${countryName(selectedNode.country)}` : 'Автовыбор узла'}</Chip>
          <Chip>{deviceIconLabel(device)}</Chip>
        </div>
      </form>
    </Sheet>
  );
}
