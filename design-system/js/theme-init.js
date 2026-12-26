/* Раннее применение сохранённой темы до первой отрисовки.
   Вынесено в отдельный файл, чтобы не нарушать CSP `script-src 'self'`. */
(function () {
  try {
    var theme = localStorage.getItem('avari-ds-theme');
    if (theme === 'keys' || theme === 'light' || theme === 'tide') {
      document.documentElement.setAttribute('data-theme', theme);
    }
  } catch (e) {}
})();
