/** Скачивание текстового файла через Blob; содержимое не попадает в URL и логи. */
export function downloadText(filename: string, content: string, contentType: string): void {
  const blob = new Blob([content], { type: contentType });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = filename;
  anchor.rel = 'noopener';
  anchor.style.display = 'none';
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  // Освобождаем blob URL сразу после запуска скачивания.
  setTimeout(() => URL.revokeObjectURL(url), 0);
}
