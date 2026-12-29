import QRCode from 'qrcode';

/**
 * QR генерируется локально self-hosted библиотекой `qrcode` (SVG, без canvas и без внешних сервисов).
 * Возвращает data: URL для <img>; CSP разрешает img-src data:.
 *
 * AWG .conf весит около 650–750 байт (версия QR 17–19), поэтому используем
 * уровень коррекции L, большой тихий отступ (4 модуля) и SVG 1024×1024 —
 * модули остаются крупными и контрастными при показе на экране и печати.
 */
export async function qrSvgDataUrl(text: string): Promise<string> {
  const svg = await QRCode.toString(text, {
    type: 'svg',
    errorCorrectionLevel: 'L',
    margin: 4,
    width: 1024,
  });
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}
