import QRCode from 'qrcode';

/**
 * QR генерируется локально self-hosted библиотекой `qrcode` (SVG, без canvas и без внешних сервисов).
 * Возвращает data: URL для <img>; CSP разрешает img-src data:.
 */
export async function qrSvgDataUrl(text: string): Promise<string> {
  const svg = await QRCode.toString(text, {
    type: 'svg',
    errorCorrectionLevel: 'M',
    margin: 1,
    width: 256,
  });
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}
