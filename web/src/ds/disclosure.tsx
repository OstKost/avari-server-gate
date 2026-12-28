import { useLayoutEffect, useRef, type ComponentPropsWithoutRef } from 'react';

// Matches the height transitions and gold accent in design-system/js/ui.js.
function animateDisclosure(body: HTMLElement, opening: boolean, finish: () => void) {
  const style = getComputedStyle(body);
  const expanded = {
    height: `${body.offsetHeight}px`,
    opacity: style.opacity,
    paddingTop: style.paddingTop,
    paddingBottom: style.paddingBottom,
    marginTop: style.marginTop,
    marginBottom: style.marginBottom,
    borderTopWidth: style.borderTopWidth,
    borderBottomWidth: style.borderBottomWidth,
  };
  const collapsed = {
    height: '0px',
    opacity: 0,
    paddingTop: '0px',
    paddingBottom: '0px',
    marginTop: '0px',
    marginBottom: '0px',
    borderTopWidth: '0px',
    borderBottomWidth: '0px',
  };
  const previousOverflow = body.style.overflow;
  body.style.overflow = 'hidden';
  const animation = body.animate(opening ? [collapsed, expanded] : [expanded, collapsed], {
    duration: opening ? 320 : 220,
    easing: style.getPropertyValue(opening ? '--ease-standard' : '--ease-in').trim() || 'ease',
    fill: 'both',
  });
  const cleanUp = () => {
    animation.cancel();
    body.style.overflow = previousOverflow;
  };
  void animation.finished.then(() => {
    finish();
    cleanUp();
  }, () => {});
  return cleanUp;
}

function canAnimate(body: HTMLElement) {
  return typeof body.animate === 'function' &&
    !window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
}

function goldAccent(element: HTMLElement) {
  element.classList.remove('is-gold-accent');
  void element.offsetWidth;
  element.classList.add('is-gold-accent');
}

export function AnimatedDetails(props: ComponentPropsWithoutRef<'details'>) {
  const stop = useRef<(() => void) | null>(null);
  useLayoutEffect(() => () => stop.current?.(), []);

  return (
    <details
      {...props}
      onClick={(event) => {
        props.onClick?.(event);
        const details = event.currentTarget;
        const summary = event.target instanceof Element ? event.target.closest('summary') : null;
        const body = details.lastElementChild;
        if (event.defaultPrevented || summary?.parentElement !== details ||
            !(body instanceof HTMLElement) || body === summary || !canAnimate(body)) return;

        event.preventDefault();
        if (stop.current) return;
        const opening = !details.open;
        if (opening) {
          details.open = true;
          goldAccent(details);
        }
        stop.current = animateDisclosure(body, opening, () => {
          details.open = opening;
          stop.current = null;
        });
      }}
    />
  );
}

export function AnimatedAnswer({ expanded, ...props }: ComponentPropsWithoutRef<'p'> & { expanded: boolean }) {
  const answer = useRef<HTMLParagraphElement>(null);
  const initial = useRef(expanded);
  const previous = useRef(expanded);

  useLayoutEffect(() => {
    const body = answer.current;
    if (!body || previous.current === expanded) return;
    previous.current = expanded;
    if (!canAnimate(body)) {
      body.hidden = !expanded;
      return;
    }
    if (expanded) {
      body.hidden = false;
      if (body.parentElement) goldAccent(body.parentElement);
    }
    return animateDisclosure(body, expanded, () => { body.hidden = !expanded; });
  }, [expanded]);

  return <p {...props} ref={answer} hidden={!initial.current} aria-hidden={!expanded} />;
}
