import { CabinetPage } from './CabinetPage';

/** Защищённая страница профиля: открывает личный кабинет с шитом деталей ключа. */
export function ProfilePage({ profileId }: { profileId: string }) {
  return <CabinetPage initialDetailProfileId={profileId} />;
}
