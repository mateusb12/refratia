export function formatNumber(value: unknown, options?: Intl.NumberFormatOptions) {
  return typeof value === 'number' && Number.isFinite(value) ? value.toLocaleString('pt-BR', options) : 'não informado'
}

const MB = 1024 * 1024
/** "1.23 MB" from 1 MB up, "456 KB" below. */
export const formatFileSize = (bytes: number) => (bytes >= MB ? `${(bytes / MB).toFixed(2)} MB` : `${Math.round(bytes / 1024)} KB`)

export const clampPercent = (value: number) => Math.max(0, Math.min(100, Math.round(value)))
