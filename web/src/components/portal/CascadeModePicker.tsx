import type { CascadeMode } from '../../api/types';
import { CASCADE_MODES, CASCADE_MODE_HINTS, CASCADE_MODE_LABELS } from '../../lib/cascadeMode';

export function CascadeModePicker({
  value,
  onChange,
  id = 'cascade-mode',
  disabled = false,
}: {
  value: CascadeMode;
  onChange: (mode: CascadeMode) => void;
  id?: string;
  disabled?: boolean;
}) {
  const labelId = `${id}-label`;
  const hintId = `${id}-hint`;
  return (
    <div className="field" data-testid="cascade-mode-field">
      <span className="field__label" id={labelId}>
        Режим каскада
      </span>
      <div
        className="segmented segmented--block"
        role="group"
        aria-labelledby={labelId}
        aria-describedby={hintId}
      >
        {CASCADE_MODES.map((mode) => (
          <button
            key={mode}
            type="button"
            className={`segmented__item${value === mode ? ' is-active' : ''}`}
            aria-pressed={value === mode}
            data-testid={`cascade-mode-${mode}`}
            disabled={disabled}
            onClick={() => onChange(mode)}
          >
            {CASCADE_MODE_LABELS[mode]}
          </button>
        ))}
      </div>
      <p className="field__hint" id={hintId}>
        {CASCADE_MODE_HINTS[value]}
      </p>
    </div>
  );
}
