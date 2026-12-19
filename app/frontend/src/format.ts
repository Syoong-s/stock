import type { Prob, Settings } from './api'

// amount presents RMB in Chinese units, leaving absent provider fields blank.
export function amount(n?: number, unit = ''): string {
  if (n === undefined || !Number.isFinite(n) || n === 0) return '—'
  return (
    (n >= 1e8
      ? (n / 1e8).toFixed(2) + '亿'
      : n >= 1e4
        ? (n / 1e4).toFixed(2) + '万'
        : n.toFixed(n % 1 === 0 ? 0 : 2)) + unit
  )
}
// signed keeps percentage points distinct from fractions.
export function signed(n: number, decimals = 2, suffix = '%') {
  return (n > 0 ? '+' : '') + n.toFixed(decimals) + suffix
}
// pct formats a probability, not an already scaled return.
export function pct(n: number, digits = 1) {
  return (100 * n).toFixed(digits) + '%'
}
// price avoids implying that missing quotes traded at zero.
export function price(n?: number) {
  return n && Number.isFinite(n) ? n.toFixed(2) : '—'
}
// tone decouples the economic sign from the user's color preference.
export function tone(n: number) {
  return n > 0 ? 'up' : n < 0 ? 'down' : 'flat'
}
// probabilities uses largest remainders so the shown percentages sum to 100.
export function probabilities(p: Prob): string[] {
  const points = p.map((n) => Math.floor(n * 1000))
  const order = p.map((n, i) => ({ i, rest: n * 1000 - points[i] })).sort((a, b) => b.rest - a.rest)
  const missing = Math.round(1000 - points.reduce((a, b) => a + b, 0))
  for (let i = 0; i < Math.min(missing, 3); i++) points[order[i].i]++
  return points.map((n) => (n / 10).toFixed(1) + '%')
}
// stamp reads Beijing timestamps already normalized by the host.
export function stamp(iso: string, seconds = false) {
  return iso.slice(5, 10).replace('-', '/') + ' ' + iso.slice(11, seconds ? 19 : 16)
}
// market maps the validated exchange prefix to its desktop label.
export function market(symbol: string) {
  return ({ sh: '沪', sz: '深', bj: '京' } as Record<string, string>)[symbol.slice(0, 2)] ?? ''
}
// ticker returns the local security identifier including the exchange.
export function ticker(symbol: string) {
  return symbol.slice(2) + '.' + symbol.slice(0, 2).toUpperCase()
}
// errorMessage normalizes Go binding rejections and JS exceptions.
export function errorMessage(err: unknown) {
  return err instanceof Error ? err.message : String(err || '操作未完成，请重试')
}
// applyAppearance previews appearance consistently across portals and dialogs.
export function applyAppearance(s: Settings) {
  const root = document.documentElement
  root.dataset.theme = s.theme
  root.dataset.font = s.font
  root.dataset.redUp = String(s.redUp)
  root.style.fontSize = s.size + 'px'
}
