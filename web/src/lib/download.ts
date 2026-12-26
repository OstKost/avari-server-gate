/** Скачивание текстового файла через Blob; содержимое не попадает в URL и логи. */
export function downloadText(
  filename: string,
  content: string,
  contentType: string,
  options?: { forceDownload?: boolean },
): void {
  // В Telegram WebView (особенно iOS) text/plain blob открывается предпросмотром
  // вместо сохранения файла. application/octet-stream заставляет скачать файл.
  const type = options?.forceDownload ? 'application/octet-stream' : contentType;
  const blob = new Blob([content], { type });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = filename;
  anchor.rel = 'noopener';
  anchor.style.display = 'none';
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  // Даём WebView время начать скачивание/открытие blob перед освобождением URL.
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
