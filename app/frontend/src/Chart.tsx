import { useId, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { CandlestickChart, ChartSpline, Maximize2, Minimize2 } from 'lucide-react'
import type { Bar, Detail, Session } from './api'
import { amount, price, signed, tone } from './format'
import { IconButton, Modal } from './ui'

type Frame = 'minute' | 'week' | 'month' | 'quarter' | 'year'
type Tick = Bar & { x: number; time: string; reference: number }
type PlotData = { ticks: Tick[]; labels: [number, string][]; reference: number; daily: boolean }
const frames: [Frame, string][] = [
  ['minute', '分时'],
  ['week', '五日'],
  ['month', '近一月'],
  ['quarter', '近三月'],
  ['year', '近一年'],
]

// minuteIndex removes the lunch break and retains the 13:00 observation.
function minuteIndex(hhmm: number) {
  const minutes = Math.floor(hhmm / 100) * 60 + (hhmm % 100)
  return Math.min(241, Math.max(0, minutes >= 780 ? minutes - 780 + 121 : minutes - 570))
}
// shortTime formats compact integer session times (e.g. 935).
function shortTime(t: number) {
  return String(t)
    .padStart(4, '0')
    .replace(/(..)(..)/, '$1:$2')
}

// intraday converts cumulative share counts to per-minute volume. The
// auction path ends at 15:00; post-close prints remain in week.json.
function intraday(s: Session, day: number, days: number, step: number): Tick[] {
  const out: Tick[] = []
  let before = 0
  let previous = s.previous || s.points[0]?.[1] || 0
  const points = s.points.filter((p) => p[0] <= 1500)
  for (let i = 0; i < points.length; i++) {
    if (i % step !== 0 && i !== points.length - 1) continue
    const [time, close, cum] = points[i]
    const volume = Math.max(0, cum - before)
    before = cum
    const x = (day + minuteIndex(time) / 241) / days
    out.push({
      date: s.date,
      open: previous,
      high: Math.max(close, previous),
      low: Math.min(close, previous),
      close,
      volume,
      x,
      time: shortTime(time),
      reference: previous,
    })
    previous = close
  }
  return out
}

// series never fills missing minutes with synthetic prices. For multi-day
// views the first previous close is the common percentage reference.
function series(d: Detail, frame: Frame): PlotData {
  const { quote: q, minutes } = d.week!
  const daily = frame !== 'minute' && frame !== 'week'
  if (daily) {
    const n = frame === 'month' ? 22 : frame === 'quarter' ? 65 : 250
    const bars = (d.bars ?? []).slice(-n)
    const ticks = bars.map((b, i) => ({
      ...b,
      x: (i + 0.5) / bars.length,
      time: '',
      reference: bars[i - 1]?.close ?? b.open,
    }))
    const labels: [number, string][] = []
    const count = Math.min(5, ticks.length)
    for (let i = 0; i < count; i++) {
      const b = ticks[Math.round((i * (ticks.length - 1)) / Math.max(1, count - 1))]
      labels.push([b.x, b.date.slice(5).replace('-', '/')])
    }
    return { ticks, labels, reference: ticks[0]?.close ?? q.previous, daily }
  }
  const sessions = frame === 'minute' ? minutes.filter((s) => s.date === q.date) : minutes.slice(-5)
  const ticks = sessions.flatMap((s, i) => intraday(s, i, sessions.length, frame === 'minute' ? 1 : 5))
  const labels: [number, string][] =
    frame === 'minute'
      ? [
          [0, '09:30'],
          [0.25, '10:30'],
          [0.5, '11:30 / 13:00'],
          [0.75, '14:00'],
          [1, '15:00'],
        ]
      : sessions.map((s, i) => [(i + 0.5) / sessions.length, s.date.slice(5).replace('-', '/')])
  const reference = frame === 'minute' ? q.previous : sessions[0]?.previous || ticks[0]?.close || q.previous
  return { ticks, labels, reference, daily }
}

// Sparkline keeps price direction legible without adding duplicate axes.
export function Sparkline({ data }: { data: number[] }) {
  if (data.length < 2) return <span className="spark-empty" />
  const lo = Math.min(...data),
    hi = Math.max(...data)
  const points = data
    .map(
      (p, i) =>
        `${((i * 58) / (data.length - 1)).toFixed(1)},${hi === lo ? 13 : (23 - (20 * (p - lo)) / (hi - lo)).toFixed(1)}`,
    )
    .join(' ')
  return (
    <svg className="spark" viewBox="0 0 58 26" aria-hidden="true">
      <polyline
        points={points}
        fill="none"
        stroke="currentColor"
        strokeWidth="1.55"
        strokeLinejoin="round"
        strokeLinecap="round"
      />
    </svg>
  )
}

// useSize keeps chart fonts and strokes at device-independent sizes.
function useSize() {
  const ref = useRef<HTMLDivElement>(null)
  const [size, setSize] = useState([0, 0])
  useLayoutEffect(() => {
    const observer = new ResizeObserver(([entry]) => {
      setSize([Math.floor(entry.contentRect.width), Math.floor(entry.contentRect.height)])
    })
    observer.observe(ref.current!)
    return () => observer.disconnect()
  }, [])
  return { ref, width: size[0], height: size[1] }
}

// Plot draws price, return and volume with shared cursor and keyboard access.
function Plot({ data, candle }: { data: PlotData; candle: boolean }) {
  const { ref, width: W, height: H } = useSize()
  const [hover, setHover] = useState<number | null>(null)
  const gradient = useId().replaceAll(':', '')
  const { ticks, labels, reference, daily } = data
  const last = ticks[ticks.length - 1]
  const small = W < 610
  const top = 13
  const bottom = H - 28
  const volumeH = Math.round(Math.min(82, H * 0.17))
  const base = bottom - volumeH - 16
  const values = ticks.flatMap((t) => (candle ? [t.high, t.low] : [t.close]))
  const min = Math.min(...values),
    max = Math.max(...values)
  const diff = Math.max(max - min, 0.04, reference * 0.003)
  const half = Math.max(max - reference, reference - min, diff * 0.5) * 1.07
  const padding = Math.max(0.025, diff * 0.08)
  const hi = daily ? max + padding : reference + half
  const lo = daily ? min - padding : reference - half
  const fontSize = Number.parseFloat(document.documentElement.style.fontSize) || 15
  const left = Math.max(
    small ? 52 : 62,
    Math.ceil(Math.max(hi.toFixed(2).length, lo.toFixed(2).length) * fontSize * 0.48 + 12),
  )
  const pctDigits = small ? 1 : 2
  const percent = last ? Math.max(Math.abs(hi / reference - 1), Math.abs(lo / reference - 1)) * 100 : 0
  const right =
    W - Math.max(small ? 50 : 61, Math.ceil((percent.toFixed(pctDigits).length + 2) * fontSize * 0.48 + 15))
  const span = Math.max(1, right - left)
  const maxVolume = Math.max(1, ...ticks.map((t) => t.volume))
  const tw = Math.max(0.8, Math.min(14, (span / (daily ? ticks.length : Math.max(242, ticks.length))) * 0.75))
  const X = (x: number) => left + span * x
  const Y = (y: number) => top + ((hi - y) / Math.max(hi - lo, 1e-6)) * (base - top)
  const path = ticks.map((t, i) => `${i ? 'L' : 'M'}${X(t.x).toFixed(1)} ${Y(t.close).toFixed(1)}`).join('')
  const active = hover === null ? null : ticks[hover]
  // nearest searches actual observed coordinates, including gaps.
  function nearest(clientX: number) {
    if (!ref.current) return
    const x = clientX - ref.current.getBoundingClientRect().x
    if (!last || x < left - 4 || x > right + 4) {
      setHover(null)
      return
    }
    let best = 0
    for (let i = 1; i < ticks.length; i++)
      if (Math.abs(X(ticks[i].x) - x) < Math.abs(X(ticks[best].x) - x)) best = i
    setHover(best)
  }
  return (
    <div
      className="plot"
      ref={ref}
      tabIndex={last ? 0 : -1}
      role="img"
      aria-label={last ? `价格走势，最新 ${price(last.close)}，用方向键逐点查看` : '暂无走势数据'}
      onPointerMove={(e) => nearest(e.clientX)}
      onPointerLeave={() => setHover(null)}
      onBlur={() => setHover(null)}
      onKeyDown={(e) => {
        if (e.key === 'Escape') setHover(null)
        if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
          e.preventDefault()
          setHover(
            Math.max(
              0,
              Math.min(ticks.length - 1, (hover ?? ticks.length - 1) + (e.key === 'ArrowLeft' ? -1 : 1)),
            ),
          )
        }
      }}
    >
      {!last ? (
        <div className="no-chart">暂无这段时间的行情，可切换周期或刷新</div>
      ) : (
        W > 0 &&
        H > 0 && (
          <>
            <svg width={W} height={H} className="chart-svg" aria-hidden="true">
              <defs>
                <linearGradient id={gradient} x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor="var(--line)" stopOpacity={0.16} />
                  <stop offset="100%" stopColor="var(--line)" stopOpacity={0.008} />
                </linearGradient>
              </defs>
              {[0, 0.25, 0.5, 0.75, 1].map((v) => {
                const y = top + (base - top) * v
                const value = hi - (hi - lo) * v
                const change = (value / reference - 1) * 100
                return (
                  <g key={v}>
                    <line
                      x1={left}
                      y1={y}
                      x2={right}
                      y2={y}
                      stroke={v === 0.5 && !daily ? 'var(--muted)' : 'var(--grid)'}
                      strokeDasharray={v === 0.5 && !daily ? '4 4' : undefined}
                    />
                    <text x={left - 10} y={y + 4} textAnchor="end">
                      {value.toFixed(2)}
                    </text>
                    <text x={right + 10} y={y + 4} className={Math.abs(change) < 0.001 ? '' : tone(change)}>
                      {signed(Math.abs(change) < 0.001 ? 0 : change, pctDigits)}
                    </text>
                  </g>
                )
              })}
              {labels.map(([p, label]) => (
                <g key={p}>
                  {p > 0.02 && p < 0.98 && (
                    <line
                      x1={X(p)}
                      x2={X(p)}
                      y1={top}
                      y2={bottom}
                      stroke="var(--grid)"
                      strokeDasharray="2 4"
                    />
                  )}
                  <text x={X(p)} y={H - 6} textAnchor={p < 0.04 ? 'start' : p > 0.96 ? 'end' : 'middle'}>
                    {label}
                  </text>
                </g>
              ))}
              <line x1={left} x2={right} y1={bottom} y2={bottom} stroke="var(--grid)" />
              <text x={left - 10} y={bottom - volumeH + 9} textAnchor="end">
                成交量
              </text>
              {ticks.map((t, i) => {
                const fill = t.close >= t.open ? 'var(--up)' : 'var(--down)'
                const h = (t.volume / maxVolume) * volumeH
                return (
                  <g key={i}>
                    <rect
                      x={X(t.x) - tw / 2}
                      y={bottom - h}
                      height={h}
                      width={tw}
                      fill={fill}
                      opacity={0.48}
                    />
                    {candle && (
                      <>
                        <line
                          x1={X(t.x)}
                          x2={X(t.x)}
                          y1={Y(t.high)}
                          y2={Y(t.low)}
                          stroke={fill}
                          strokeWidth={1.2}
                        />
                        <rect
                          x={X(t.x) - tw / 2}
                          y={Y(Math.max(t.close, t.open))}
                          height={Math.max(1, Math.abs(Y(t.close) - Y(t.open)))}
                          width={tw}
                          rx={0.8}
                          fill={fill}
                        />
                      </>
                    )}
                  </g>
                )
              })}
              {!candle && (
                <>
                  <path
                    d={path + ` L${X(last.x)} ${base} L${X(ticks[0].x)} ${base} Z`}
                    fill={`url(#${gradient})`}
                  />
                  <path
                    d={path}
                    fill="none"
                    stroke="var(--line)"
                    strokeWidth={1.85}
                    strokeLinejoin="round"
                    strokeLinecap="round"
                  />
                  {!active && (
                    <g>
                      <circle cx={X(last.x)} cy={Y(last.close)} r={7} fill="var(--line)" opacity=".15" />
                      <circle
                        cx={X(last.x)}
                        cy={Y(last.close)}
                        r={3.6}
                        fill="var(--line)"
                        stroke="var(--paper)"
                        strokeWidth={1.3}
                      />
                    </g>
                  )}
                </>
              )}
              {active && (
                <g>
                  <line
                    x1={X(active.x)}
                    x2={X(active.x)}
                    y1={top}
                    y2={bottom}
                    stroke="var(--muted)"
                    strokeDasharray="4 3"
                  />
                  <line
                    x1={left}
                    x2={right}
                    y1={Y(active.close)}
                    y2={Y(active.close)}
                    stroke="var(--muted)"
                    strokeDasharray="4 3"
                  />
                  <circle
                    cx={X(active.x)}
                    cy={Y(active.close)}
                    r={4.2}
                    fill="var(--line)"
                    stroke="var(--paper)"
                    strokeWidth={1.8}
                  />
                </g>
              )}
            </svg>
            {active && (
              <aside
                className="chart-tip"
                role="status"
                style={active.x > 0.55 ? { left: left + 12 } : { right: W - right + 12 }}
              >
                <strong>
                  {active.date} {active.time}
                </strong>
                <div>
                  价格 <b className={tone(active.close - reference)}>{price(active.close)}</b>
                </div>
                <div>
                  相对基准{' '}
                  <b className={tone(active.close - reference)}>
                    {signed((active.close / reference - 1) * 100)}
                  </b>
                </div>
                {daily && (
                  <>
                    <div>
                      开盘 / 最高{' '}
                      <b>
                        {price(active.open)} / {price(active.high)}
                      </b>
                    </div>
                    <div>
                      最低 <b>{price(active.low)}</b>
                    </div>
                  </>
                )}
                <div>
                  成交量 <b>{amount(active.volume, '股')}</b>
                </div>
              </aside>
            )}
          </>
        )
      )}
    </div>
  )
}

// Chart retains the selected period when expanding and restoring the plot.
export function Chart({ d }: { d: Detail }) {
  const [chosen, setFrame] = useState<Frame | null>(null)
  const frame = chosen ?? (d.week?.minutes.some((s) => s.date === d.week?.quote.date) ? 'minute' : 'month')
  const [candle, setCandle] = useState(false)
  const [full, setFull] = useState(false)
  const data = useMemo(() => series(d, frame), [d, frame])
  const controls = (
    <div className="chart-controls">
      <div className="periods" role="group" aria-label="走势周期">
        {frames.map(([v, name]) => (
          <button key={v} type="button" aria-pressed={frame === v} onClick={() => setFrame(v)}>
            {name}
          </button>
        ))}
      </div>
      <div className="tools">
        {data.daily && <span className="adjusted">{d.adjusted ? '前复权' : '不复权'}</span>}
        <IconButton label="折线图" aria-pressed={!candle || !data.daily} onClick={() => setCandle(false)}>
          <ChartSpline />
        </IconButton>
        <IconButton
          label="日 K 线"
          aria-pressed={candle && data.daily}
          onClick={() => {
            if (!data.daily) setFrame('quarter')
            setCandle(true)
          }}
        >
          <CandlestickChart />
        </IconButton>
        <i />
        <IconButton label={full ? '还原图表' : '展开图表'} onClick={() => setFull(!full)}>
          {full ? <Minimize2 /> : <Maximize2 />}
        </IconButton>
      </div>
    </div>
  )
  return (
    <div className="chart-wrap">
      {controls}
      <Plot key={frame} data={data} candle={candle && data.daily} />
      {full && (
        <Modal title={d.name + ' · 价格走势'} kind="chart-modal" close={() => setFull(false)}>
          {controls}
          <Plot key={frame} data={data} candle={candle && data.daily} />
        </Modal>
      )}
    </div>
  )
}
