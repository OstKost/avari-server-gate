import { Children, isValidElement, useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactNode } from 'react';
import { Icon } from './ui';

type Option = { value: string; disabled?: boolean; children?: ReactNode };

export function Dropdown({
  id,
  name,
  value,
  onValueChange,
  disabled,
  children,
  'aria-label': label,
}: {
  id?: string;
  name?: string;
  value: string;
  onValueChange: (value: string) => void;
  disabled?: boolean;
  children: ReactNode;
  'aria-label'?: string;
}) {
  const menuId = useId();
  const triggerId = id ?? `${menuId}-trigger`;
  const search = useRef({ text: '', time: 0 });
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const [expanded, setExpanded] = useState(false);
  const [highlight, setHighlight] = useState(-1);
  const [position, setPosition] = useState({ up: false, right: false, maxHeight: 280 });
  const options = Children.toArray(children).flatMap((child) =>
    isValidElement<Option>(child) && child.type === 'option' ? [{ ...child.props, text: Children.toArray(child.props.children).join('').trim() }]
      : [],
  );
  const selected = options.findIndex((option) => option.value === value);
  const enabled = options.flatMap((option, index) => option.disabled ? [] : [index]);
  const open = expanded && !disabled;

  useLayoutEffect(() => {
    if (!open || !trigger.current || !menu.current) return;
    const rect = trigger.current.getBoundingClientRect();
    let top = 0;
    let bottom = window.innerHeight;
    let right = window.innerWidth;
    for (let parent = root.current?.parentElement; parent && parent !== document.body; parent = parent.parentElement) {
      const css = getComputedStyle(parent);
      if (/(auto|scroll|hidden|clip)/.test(css.overflowY)) {
        const bounds = parent.getBoundingClientRect();
        top = Math.max(top, bounds.top);
        bottom = Math.min(bottom, bounds.bottom);
      }
      if (/(auto|scroll|hidden|clip)/.test(css.overflowX)) {
        right = Math.min(right, parent.getBoundingClientRect().right);
      }
    }
    const below = bottom - rect.bottom - 8;
    const above = rect.top - top - 8;
    const up = below < Math.min(280, menu.current.scrollHeight) && above > below;
    setPosition({
      up,
      right: rect.left + menu.current.offsetWidth > right - 8,
      maxHeight: Math.min(280, Math.max(40, up ? above : below)),
    });
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const outside = (event: PointerEvent) => {
      if (event.target instanceof Node && !root.current?.contains(event.target)) setExpanded(false);
    };
    document.addEventListener('pointerdown', outside);
    return () => document.removeEventListener('pointerdown', outside);
  }, [open]);

  useLayoutEffect(() => {
    if (open) menu.current?.children[highlight]?.scrollIntoView?.({ block: 'nearest' });
  }, [open, highlight]);

  const showMenu = () => {
    setHighlight(enabled.includes(selected) ? selected : (enabled[0] ?? -1));
    setExpanded(true);
  };

  const choose = (index: number) => {
    const option = options[index];
    if (!option || option.disabled) return;
    onValueChange(option.value);
    setExpanded(false);
  };

  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (event.key === 'Escape' && open) {
      event.preventDefault();
      event.stopPropagation();
      setExpanded(false);
    } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      if (!open) {
        showMenu();
        return;
      }
      const direction = event.key === 'ArrowDown' ? 1 : -1;
      const current = enabled.indexOf(highlight);
      const next = current < 0 ? (direction === 1 ? 0 : enabled.length - 1) : current + direction;
      setHighlight(enabled[(next + enabled.length) % enabled.length] ?? -1);
    } else if (open && (event.key === 'Home' || event.key === 'End')) {
      event.preventDefault();
      setHighlight(enabled[event.key === 'Home' ? 0 : enabled.length - 1] ?? -1);
    } else if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      if (open) choose(highlight);
      else showMenu();
    } else if (event.key.length === 1 && !event.ctrlKey && !event.altKey && !event.metaKey) {
      event.preventDefault();
      const time = Date.now();
      const text = (time - search.current.time < 450 ? search.current.text : '') + event.key.toLocaleLowerCase();
      search.current = { text, time };
      if (!open) showMenu();
      const match = enabled.find((index) => options[index]?.text.toLocaleLowerCase().startsWith(text));
      if (match !== undefined) setHighlight(match);
    }
  };

  return (
    <div ref={root} className={`dropdown${open ? ' is-open' : ''}${position.up ? ' dropdown--up' : ''}${position.right ? ' dropdown--right' : ''}`}>
      {name && <input type="hidden" name={name} value={value} disabled={disabled} />}
      <button
        ref={trigger}
        id={triggerId}
        type="button"
        role="combobox"
        className="dropdown__trigger"
        aria-label={label}
        aria-expanded={open}
        aria-controls={menuId}
        aria-activedescendant={open && highlight >= 0 ? `${menuId}-${highlight}` : undefined}
        disabled={disabled}
        onBlur={() => setExpanded(false)}
        onKeyDown={onKeyDown}
        onClick={() => {
          trigger.current?.focus({ preventScroll: true });
          if (open) setExpanded(false);
          else showMenu();
        }}
      >
        <span className="dropdown__value">{options[selected]?.text ?? options[0]?.text}</span>
        <Icon name="chevron-down" className="dropdown__chevron" />
      </button>
      <div ref={menu} className="dropdown__menu" id={menuId} role="listbox" aria-labelledby={triggerId} aria-hidden={!open} style={{ maxHeight: position.maxHeight }}>
        {options.map((option, index) => {
          const separator = option.text.indexOf(' — ');
          const title = separator < 0 ? option.text : option.text.slice(0, separator);
          const hint = separator < 0 ? '' : option.text.slice(separator + 3);
          return (
            <div
              key={option.value}
              id={`${menuId}-${index}`}
              role="option"
              aria-selected={index === selected}
              aria-disabled={option.disabled || undefined}
              className={`dropdown__option${index === selected ? ' is-selected' : ''}${index === highlight ? ' is-highlighted' : ''}${option.disabled ? ' is-disabled' : ''}`}
              style={{ '--i': index } as CSSProperties}
              onMouseDown={(event) => event.preventDefault()}
              onClick={() => choose(index)}
            >
              <span className="dropdown__option-text">
                <span className="dropdown__option-title">{title}</span>
                {hint && <span className="dropdown__option-hint">{hint}</span>}
              </span>
              <Icon name="check" className="dropdown__option-check" />
            </div>
          );
        })}
      </div>
    </div>
  );
}
