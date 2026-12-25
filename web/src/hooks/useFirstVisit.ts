import { useEffect, useRef } from 'react';
import { useAuth } from '../auth/AuthContext';

/**
 * Отмечает первый вход активного пользователя в веб-кабинет или TMA.
 * Уведомления администратору отправляет Control Plane; ошибка отметки не должна
 * мешать работе кабинета, поэтому она не показывается пользователю.
 */
export function useFirstVisit(surface: 'cabinet' | 'tma') {
  const { api, status, user } = useAuth();
  const sent = useRef(false);

  useEffect(() => {
    if (sent.current || status !== 'authenticated' || !user || user.status !== 'active') return;
    sent.current = true;
    void api.recordVisit(surface).catch(() => {
      // Повторим только при следующем монтировании/входе, без spam-ретраев.
      sent.current = false;
    });
  }, [api, status, surface, user]);
}
