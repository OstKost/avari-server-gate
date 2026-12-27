import type { Profile } from '../../api/types';
import { NoticeBox } from '../../ds/ui';

type ProfileSummary = Pick<Profile, 'protocol' | 'status' | 'created_at'>;

export function AwgReimportNotice({ profiles }: { profiles: readonly ProfileSummary[] }) {
  // The cutover time is published only after every Gate exports both routes.
  const cutoff = Date.parse(import.meta.env.VITE_AWG_IPV6_ROLLOUT_AT ?? '');
  if (!profiles.some((p) => p.protocol === 'awg' && p.status === 'active' && Date.parse(p.created_at) < cutoff)) {
    return null;
  }

  return (
    <NoticeBox tone="warning" title="Обновите конфигурацию AmneziaWG">
      Если вы ещё не обновляли профиль для защиты от утечек IPv6, скачайте файл .conf заново.
      В приложении VPN отключите старый профиль и замените его через импорт файла на каждом устройстве.
      Ключ и срок действия сохранятся.
    </NoticeBox>
  );
}
