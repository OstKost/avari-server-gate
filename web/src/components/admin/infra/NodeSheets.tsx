import type { Node, Protocol } from '../../../api/types';
import { PROTOCOLS, PROTOCOL_LABELS } from '../../../api/types';
import { Btn, Sheet } from '../../../ds/ui';
import type { CapFormRow } from './NodeCards';

export function NodeEditSheet({
  target,
  name,
  setName,
  country,
  setCountry,
  enabled,
  setEnabled,
  adminOnly,
  setAdminOnly,
  billingExclusive,
  setBillingExclusive,
  monthlyCost,
  setMonthlyCost,
  busy,
  onClose,
  onSave,
}: {
  target: Node;
  name: string;
  setName: (value: string) => void;
  country: string;
  setCountry: (value: string) => void;
  enabled: boolean;
  setEnabled: (value: boolean) => void;
  adminOnly: boolean;
  setAdminOnly: (value: boolean) => void;
  billingExclusive: boolean;
  setBillingExclusive: (value: boolean) => void;
  monthlyCost: string;
  setMonthlyCost: (value: string) => void;
  busy: boolean;
  onClose: () => void;
  onSave: () => void;
}) {
  return (
    <Sheet
      open
      onClose={onClose}
      title={`Изменить узел ${target.display_name}`}
      eyebrow="Узел"
      subtitle={`revision ${target.revision} · ${target.node_id}`}
      variant="center"
      footer={
        <>
          <Btn variant="secondary" onClick={onClose}>
            Отмена
          </Btn>
          <Btn onClick={onSave} busy={busy}>
            Сохранить
          </Btn>
        </>
      }
    >
      <div className="form-grid">
        <div className="field">
          <label className="field__label" htmlFor="node-display-name">
            Отображаемое имя
          </label>
          <input
            className="input"
            id="node-display-name"
            type="text"
            maxLength={64}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <p className="field__hint">Меняется без перевыпуска ключей и смены credential_id.</p>
        </div>
        <div className="field">
          <label className="field__label" htmlFor="node-country">
            Страна (ISO 3166-1 alpha-2)
          </label>
          <input
            className="input"
            id="node-country"
            type="text"
            maxLength={2}
            value={country}
            onChange={(e) => setCountry(e.target.value.toUpperCase())}
          />
        </div>
      </div>
      <label className="checkbox-row">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        <span>Узел включён (enabled)</span>
      </label>
      <label className="checkbox-row">
        <input type="checkbox" checked={adminOnly} onChange={(e) => setAdminOnly(e.target.checked)} />
        <span>admin_only (Mithlond: только администраторы, не fallback)</span>
      </label>
      <div className="field">
        <label className="field__label" htmlFor="node-monthly-cost">
          Стоимость сервера, Ł в месяц (для общих серверов биллинга)
        </label>
        <input
          className="input"
          id="node-monthly-cost"
          type="number"
          min={0}
          step={1}
          value={monthlyCost}
          onChange={(e) => setMonthlyCost(e.target.value)}
        />
      </div>
      <label className="checkbox-row">
        <input
          type="checkbox"
          checked={billingExclusive}
          onChange={(e) => setBillingExclusive(e.target.checked)}
        />
        <span>Эксклюзивный сервер (например Entmoot): бесплатный, только для тарифа Эксклюзив</span>
      </label>
      <p className="muted small">
        Отправляется PATCH с <code>confirm: true</code> и <code>expected_revision: {target.revision}</code>.
      </p>
    </Sheet>
  );
}

export function CapabilitiesSheet({
  target,
  form,
  onUpdate,
  busy,
  onClose,
  onSave,
}: {
  target: Node;
  form: Record<Protocol, CapFormRow>;
  onUpdate: (protocol: Protocol, patch: Partial<CapFormRow>) => void;
  busy: boolean;
  onClose: () => void;
  onSave: () => void;
}) {
  return (
    <Sheet
      open
      onClose={onClose}
      title={`Capabilities: ${target.display_name}`}
      eyebrow="Capabilities узла"
      subtitle={`PUT · expected_revision ${target.revision}`}
      variant="center"
      wide
      footer={
        <>
          <Btn variant="secondary" onClick={onClose}>
            Отмена
          </Btn>
          <Btn onClick={onSave} busy={busy}>
            Сохранить capabilities
          </Btn>
        </>
      }
    >
      <p className="muted small" style={{ margin: 0 }}>
        PUT заменяет список capabilities узла. Отметьте протоколы и флаги; текущее число credentials сохраняется.
      </p>
      <div className="table-wrap">
        <table className="table table--compact">
          <thead>
            <tr>
              <th>Протокол</th>
              <th>вкл.</th>
              <th>direct</th>
              <th>entry</th>
              <th>exit</th>
              <th>split</th>
              <th>max</th>
            </tr>
          </thead>
          <tbody>
            {PROTOCOLS.map((protocol) => {
              const row = form[protocol];
              return (
                <tr key={protocol}>
                  <td>{PROTOCOL_LABELS[protocol]}</td>
                  <td>
                    <input
                      type="checkbox"
                      aria-label={`${protocol} включён`}
                      checked={row.include}
                      onChange={(e) => onUpdate(protocol, { include: e.target.checked })}
                    />
                  </td>
                  <td>
                    <input
                      type="checkbox"
                      aria-label={`${protocol} direct`}
                      checked={row.direct}
                      disabled={!row.include}
                      onChange={(e) => onUpdate(protocol, { direct: e.target.checked })}
                    />
                  </td>
                  <td>
                    <input
                      type="checkbox"
                      aria-label={`${protocol} cascade_entry`}
                      checked={row.cascade_entry}
                      disabled={!row.include}
                      onChange={(e) => onUpdate(protocol, { cascade_entry: e.target.checked })}
                    />
                  </td>
                  <td>
                    <input
                      type="checkbox"
                      aria-label={`${protocol} cascade_exit`}
                      checked={row.cascade_exit}
                      disabled={!row.include}
                      onChange={(e) => onUpdate(protocol, { cascade_exit: e.target.checked })}
                    />
                  </td>
                  <td>
                    <input
                      type="checkbox"
                      aria-label={`${protocol} split_enabled`}
                      checked={row.split_enabled}
                      disabled={!row.include}
                      onChange={(e) => onUpdate(protocol, { split_enabled: e.target.checked })}
                    />
                  </td>
                  <td>
                    <input
                      className="input"
                      style={{ width: 84, minHeight: 34, padding: '6px 8px' }}
                      type="number"
                      min={0}
                      placeholder="без лимита"
                      aria-label={`${protocol} max_credentials`}
                      value={row.max_credentials}
                      disabled={!row.include}
                      onChange={(e) => onUpdate(protocol, { max_credentials: e.target.value })}
                    />
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      <p className="muted small" style={{ margin: 0 }}>
        Пустое поле max — без лимита (0). Отправляется PUT с <code>confirm: true</code> и{' '}
        <code>expected_revision: {target.revision}</code>.
      </p>
    </Sheet>
  );
}
