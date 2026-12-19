export type Provider = 'dashscope' | 'openai' | 'custom'
export type Config = { provider: Provider; model: string; baseUrl: string }
export type Settings = {
  ai: Config
  hours: number
  interval: number
  threshold: number
  band: number
  auto: boolean
  theme: 'system' | 'dark' | 'light'
  font: 'system' | 'yahei' | 'deng' | 'song'
  size: number
  redUp: boolean
}
export type Bar = {
  date: string
  open: number
  high: number
  low: number
  close: number
  volume: number
  amount?: number
}
type Level = { price: number; lots: number }
export type Quote = Bar & {
  symbol: string
  name: string
  at: string
  previous: number
  turnoverPct: number
  pe?: number
  pb?: number
  marketCapYi?: number
  limitUp?: number
  limitDown?: number
  bids: Level[]
  asks: Level[]
}
export type Session = { date: string; previous?: number; points: number[][] }
export type Week = {
  from: string
  to: string
  saved: string
  quoteSource: string
  dailySource: string
  minuteSource: string
  quote: Quote
  daily: Bar[]
  minutes: Session[]
  warnings: string[]
}
export type Prob = [number, number, number]
export type Metrics = {
  point: number
  samples: number
  tested: number
  from: string
  to: string
  brier: number
  baseline: number
  accuracy: number
  weights: number[]
}
export type Forecast = {
  ready: boolean
  targetDate: string
  action: string
  reason: string
  prob: Prob
  local: Prob
  shift: number
  ai: boolean
  intraday: boolean
  band: number
  metrics?: Metrics
  at: string
  conflict: boolean
  diverged: boolean
  fusionNote: string
  sinceReport: number
  trend: {
    fiveDay: number
    twentyDay: number
    volatility: number
    volumeRatio: number
    vwapDistance: number
    volumePeers: number
  }
  audit: { days: number; local: number; combined: number }
}
export type Report = {
  config: Config
  created: string
  expires: string
  quoteAt: string
  reference: number
  digest: string
  findings: {
    symbol: string
    summary: string
    companyView: string
    groupView: string
    industryView: string
    marketView: string
    catalyst: string
    riskNote: string
    uncertainty: string
    invalidation: string
    validHours: number
    company: number
    group: number
    industry: number
    market: number
    confidence: number
    risk: number
    surprise: number
    pricedIn: number
  }
  sources: { url: string; title: string }[]
}
export type Entry = {
  at: string
  quoteAt: string
  price: number
  action: string
  prob: Prob
  local: Prob
  ai: boolean
  shift: number
  band: number
  outcome?: { date: string; change: number }
}
export type Summary = {
  symbol: string
  name: string
  paused: boolean
  last: number
  change: number
  spark: number[]
  busy: boolean
  researching: boolean
  localOnly: boolean
  error: string
  aiError: string
  stale: boolean
}
export type Detail = Summary & {
  observed: number
  journalProblem: boolean
  week: Week | null
  bars: Bar[] | null
  adjusted: boolean
  source: string
  forecast: Forecast
  report: Report | null
  remaining: number
  log: Entry[] | null
}
export type Board = {
  version: string
  now: string
  phase: string
  calendarKnown: boolean
  root: string
  settings: Settings
  keySet: boolean
  watch: Summary[]
  detail: Detail | null
  problem: string
  demo: boolean
}
export type Request = {
  config: Config
  endpoint: string
  prompt: string
  filename: string
  data: string
  digest: string
  symbol: string
  asOf: string
  quoteAt: string
  reference: number
}
type Input = {
  symbol?: string
  flag?: boolean
  index?: number
  settings?: Settings
  key?: string
  digest?: string
}
type Result = {
  snapshot: Board
  demo: Board
  subscribe: string
  preview: Request
  save: null
  refresh: null
  pause: null
  fusion: null
  remove: string | null
  analyze: null
  cancel: null
  source: null
  folder: null
}

declare global {
  interface Window {
    go?: { desk: { Bridge: { Call: (action: string, input: Input) => Promise<unknown> } } }
    runtime?: {
      WindowMinimise(): void
      WindowToggleMaximise(): void
      WindowIsMaximised(): Promise<boolean>
      Quit(): void
    }
  }
}

// call uses the in-process IPC binding. The loopback development branch is
// removed by Vite from the production bundle.
export async function call<K extends keyof Result>(action: K, input: Input = {}): Promise<Result[K]> {
  if (window.go) return (await window.go.desk.Bridge.Call(action, input)) as Result[K]
  if (import.meta.env.DEV) {
    const r = await fetch('/__preview', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ action, input }),
    })
    const value = await r.json()
    if (!r.ok) throw new Error(value)
    return value
  }
  throw new Error('无法连接桌面服务，请重启观微')
}
