import type { ReactNode } from 'react';
import { AnimatedDetails } from '../../ds/disclosure';
import { Btn, Icon, copyToClipboard } from '../../ds/ui';

export function JournalRow({ summary, fields }: {
  summary: ReactNode;
  fields: Array<[label: string, value: ReactNode]>;
}) {
  return (
    <AnimatedDetails className="card ad-journal-row">
      <summary className="ad-journal-row__summary">
        <div className="ad-journal-row__label">{summary}</div>
        <Icon name="chevron-down" />
      </summary>
      <dl className="ad-journal-row__fields">
        {fields.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value ?? '—'}</dd></div>)}
      </dl>
    </AnimatedDetails>
  );
}

export function JournalId({ value }: { value?: string | null }) {
  if (!value) return '—';
  return (
    <div className="ad-journal-row__id">
      <code>{value}</code>
      <Btn variant="ghost" size="sm" icon="copy" onClick={() => void copyToClipboard(value)}>Копировать</Btn>
    </div>
  );
}
