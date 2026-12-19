import { useId, useState } from 'react'
import type { Entry } from './api'
import { pct, signed, stamp } from './format'
import { Segments } from './ui'

// ProbabilityHistory compares cached local and final predictions in the same
// session and return band. The x-axis is sample order, not elapsed minutes.
export function ProbabilityHistory({ entries }: { entries: Entry[] }) {
  const [direction, changeDirection] = useState<0 | 1 | 2>(0)
  const [cursor, setCursor] = useState<number | null>(null)
  const id = useId()
  const recent = entries[0]
  if (!recent) return null
  const points: Entry[] = []
  for (const e of entries) {
    if (e.band !== recent.band || e.quoteAt.slice(0, 10) !== recent.quoteAt.slice(0, 10)) break
    points.push(e)
  }
  if (points.length < 2) return null
  points.reverse()
  const last = points.length - 1
  const i = cursor === null ? last : Math.max(0, Math.min(last, cursor))
  const focus = points[i]
  const withAI = points.some((e) => e.ai)
  const values = points.flatMap((e) => [e.local[direction], e.prob[direction]])
  const low = Math.max(0, Math.floor((Math.min(...values) - 0.01) * 20) * 5)
  const high = Math.min(100, Math.ceil((Math.max(...values) + 0.01) * 20) * 5)
  const X = (index: number) => (1000 * index) / last
  const Y = (p: number) => 4 + 92 * (1 - (p * 100 - low) / (high - low))
  const path = (key: 'prob' | 'local') =>
    points.map((p, index) => X(index).toFixed(2) + ',' + Y(p[key][direction]).toFixed(2)).join(' ')
  const position = (event: React.PointerEvent<HTMLDivElement>) => {
    const box = event.currentTarget.getBoundingClientRect()
    setCursor(Math.round(((event.clientX - box.left) / box.width) * last))
  }
  const delta = (focus.prob[direction] - focus.local[direction]) * 100
  return (
    <section className="prob-history card" aria-label="当日概率变化">
      <header>
        <h3>{recent.quoteAt.slice(5, 10).replace('-', '/')} 走势概率</h3>
        <Segments
          label="概率方向"
          options={
            [
              [0, '上涨'],
              [1, '震荡'],
              [2, '下跌'],
            ] as const
          }
          value={direction}
          onChange={changeDirection}
        />
      </header>
      <div className="history-legend" id={id}>
        <time>{stamp(focus.at, true)}</time>
        <span className="selected-prob">
          {focus.ai ? '融合' : '本地'} <b>{pct(focus.prob[direction])}</b>
        </span>
        {withAI && (
          <>
            <span className="original-prob">
              纯量价 <b>{pct(focus.local[direction])}</b>
            </span>
            <span>AI 修正 {signed(delta, 2, ' 个百分点')}</span>
          </>
        )}
      </div>
      <div className="history-graph">
        <div className="history-scale">
          <span>{high}%</span>
          <span>{(high + low) / 2}%</span>
          <span>{low}%</span>
        </div>
        <div
          className="history-lines"
          onPointerMove={position}
          onPointerDown={position}
          onPointerLeave={() => setCursor(null)}
          tabIndex={0}
          role="img"
          aria-describedby={id}
          aria-label={'按记录顺序的' + ['上涨', '震荡', '下跌'][direction] + '概率，可按左右方向键逐条对照'}
          onBlur={() => setCursor(null)}
          onKeyDown={(e) => {
            if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
              e.preventDefault()
              setCursor(Math.max(0, Math.min(last, i + (e.key === 'ArrowLeft' ? -1 : 1))))
            }
            if (e.key === 'Escape') setCursor(null)
          }}
        >
          <svg preserveAspectRatio="none" viewBox="0 0 1000 100" aria-hidden="true">
            {[4, 50, 96].map((y) => (
              <line
                key={y}
                x1={0}
                x2={1000}
                y1={y}
                y2={y}
                vectorEffect="non-scaling-stroke"
                stroke="var(--grid)"
              />
            ))}
            <polyline
              points={path('prob')}
              fill="none"
              stroke="var(--line)"
              strokeWidth={2}
              vectorEffect="non-scaling-stroke"
              strokeLinejoin="round"
            />
            {withAI && (
              <polyline
                points={path('local')}
                fill="none"
                stroke="var(--muted)"
                strokeWidth={1.4}
                strokeDasharray="5 4"
                vectorEffect="non-scaling-stroke"
              />
            )}
            <line
              x1={X(i)}
              x2={X(i)}
              y1={0}
              y2={100}
              stroke="var(--faint)"
              strokeDasharray="3 3"
              vectorEffect="non-scaling-stroke"
            />
          </svg>
          <i style={{ left: X(i) / 10 + '%', top: Y(focus.prob[direction]) + '%' }} />
        </div>
      </div>
      <div className="history-endpoints">
        <span>{stamp(points[0].at)}</span>
        <span>
          {points.length} 条 · 按记录顺序 · 震荡区间 ±{recent.band}%
        </span>
        <span>{stamp(recent.at)}</span>
      </div>
    </section>
  )
}
