export const PASSWORD_POLICY_HINT = '6–256 символов, минимум одна буква и одна цифра.';

export function validatePassword(password: string): string | null {
  if (password.length < 6 || password.length > 256) {
    return 'Пароль должен быть 6–256 символов.';
  }
  if (!/\p{L}/u.test(password) || !/\p{Nd}/u.test(password)) {
    return 'Пароль должен содержать минимум одну букву и одну цифру.';
  }
  return null;
}
