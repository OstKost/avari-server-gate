import type { AvailabilityResponse, CascadeMode, Profile, Protocol, Route } from '../api/types';

export const CASCADE_MODES: CascadeMode[] = ['split', 'full'];

export const CASCADE_MODE_LABELS: Record<CascadeMode, string> = {
  split: 'Раздельный',
  full: 'Полный',
};

export const CASCADE_MODE_TECH_LABELS: Record<CascadeMode, string> = {
  split: 'split',
  full: 'full',
};

export const CASCADE_MODE_HINTS: Record<CascadeMode, string> = {
  split: 'Российские сайты идут напрямую, остальной трафик — через Exit.',
  full: 'Весь трафик проходит через каскад Entry → Exit.',
};

export function isAwgCascade(protocol: Protocol, route: Route): boolean {
  return protocol === 'awg' && route === 'cascade';
}

/** Gate умеет выбирать режим AWG-каскада, только если CP подтвердил готовность. */
export function supportsAwgCascadeModes(availability: AvailabilityResponse | null | undefined, protocol: Protocol = 'awg'): boolean {
  if (protocol !== 'awg' || !availability) return false;
  const pa = availability.protocols.find((p) => p.protocol === 'awg');
  return pa?.cascade?.awg_cascade_modes === true;
}

export function canChooseCascadeModeForCreate(
  availability: AvailabilityResponse | null | undefined,
  protocol: Protocol,
  route: Route,
): boolean {
  return isAwgCascade(protocol, route) && supportsAwgCascadeModes(availability, protocol);
}

export function canChooseCascadeModeForProfile(
  availability: AvailabilityResponse | null | undefined,
  profile: Pick<Profile, 'protocol' | 'route'>,
): boolean {
  return isAwgCascade(profile.protocol, profile.route) && supportsAwgCascadeModes(availability, profile.protocol);
}

/** legacy-профили без cascade_mode считаются раздельными (split). */
export function profileCascadeMode(profile: Pick<Profile, 'protocol' | 'route' | 'cascade_mode'>): CascadeMode | null {
  if (!isAwgCascade(profile.protocol, profile.route)) return null;
  return profile.cascade_mode ?? 'split';
}

export function profileCascadeModeLabel(profile: Pick<Profile, 'protocol' | 'route' | 'cascade_mode'>): string | null {
  const mode = profileCascadeMode(profile);
  return mode ? CASCADE_MODE_LABELS[mode] : null;
}

export function currentProfileCascadeMode(profile: Pick<Profile, 'protocol' | 'route' | 'cascade_mode'>): CascadeMode {
  return profileCascadeMode(profile) ?? 'split';
}

export function cascadeModeForCreate(
  availability: AvailabilityResponse | null | undefined,
  protocol: Protocol,
  route: Route,
  mode: CascadeMode,
): CascadeMode | undefined {
  return canChooseCascadeModeForCreate(availability, protocol, route) ? mode : undefined;
}

export function cascadeModeForRotate(
  availability: AvailabilityResponse | null | undefined,
  profile: Pick<Profile, 'protocol' | 'route' | 'cascade_mode'>,
  mode: CascadeMode | undefined,
): CascadeMode | undefined {
  if (!mode || !canChooseCascadeModeForProfile(availability, profile)) return undefined;
  return mode;
}
