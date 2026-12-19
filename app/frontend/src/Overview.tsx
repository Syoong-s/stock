import { useEffect, useRef, useState } from 'react'
import {
  Activity,
  ArrowDownRight,
  ArrowRight,
  ArrowUpRight,
  BookOpenText,
  ChevronRight,
  CircleAlert,
  Ellipsis,
  FolderOpen,
  Gauge,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Sparkles,
  Trash2,
} from 'lucide-react'
import type { Board, Detail, Forecast, Prob, Quote } from './api'
import { amount, market, pct, price, probabilities, signed, stamp, tone } from './format'
import { Chart } from './Chart'
import { Sources } from './Sources'
import { IconButton, Modal, Spinner } from './ui'

export type Actions = {
  refresh: () => void
  pause: () => void
  fusion: () => void
  remove: () => void
  folder: () => void
  model: () => void
  research: () => void
  report: () => void
  add: () => void
  cancel: () => void
}
export type ViewProps = { b: Board; d: Detail; actions: Actions }

// StockActions closes on outside presses, focus changes or Escape.
function StockActions({ d, actions: a }: { d: Detail; actions: Actions }) {
  const [open, setOpen] = useState(false)
  const box = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!open) return
    const outside = (e: Event) => {
      if (!trigger.current?.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('pointerdown', outside)
    document.addEventListener('focusin', outside)
    box.current?.querySelector('button')?.focus()
    return () => {
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('focusin', outside)
    }
  }, [open])
  // run restores the trigger before a new modal saves its focus target.
  function run(fn?: () => void) {
    setOpen(false)
    trigger.current?.querySelector('button')?.focus()
    fn?.()
  }
  return (
    <div
      ref={trigger}
      className="stock-menu"
      onKeyDown={(e) => {
        if (e.key === 'Escape') run()
      }}
    >
      <IconButton label="更多操作" className="framed" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Ellipsis />
      </IconButton>
      {open && (
        <div className="menu" ref={box}>
          <button onClick={() => run(a.pause)}>
            {d.paused ? <Play /> : <Pause />}
            {d.paused ? '恢复监控' : '暂停监控'}
          </button>
          <button onClick={() => run(a.folder)}>
            <FolderOpen />
            打开股票目录
          </button>
          <hr />
          <button className="danger" onClick={() => run(a.remove)}>
            <Trash2 />
            取消订阅
          </button>
        </div>
      )}
    </div>
  )
}

// ResearchButton makes metered requests explicit, with no paid auto-refresh.
export function ResearchButton({ b, d, actions: a }: ViewProps) {
  if (b.demo)
    return (
      <button className="btn primary" onClick={a.add}>
        <Plus />
        订阅真实股票
      </button>
    )
  if (d.paused)
    return (
      <button className="btn primary" onClick={a.pause}>
        <Play />
        恢复监控
      </button>
    )
  if (d.researching)
    return (
      <button className="btn" onClick={a.cancel}>
        <Spinner />
        停止研究
      </button>
    )
  return (
    <button className="btn primary" onClick={a.research} disabled={!d.week}>
      <Sparkles />
      {d.report ? '更新研究' : '联网研究'}
    </button>
  )
}

// StockHeader distinguishes a last traded quote from the current wall clock.
export function StockHeader(props: ViewProps) {
  const { d, b, actions: a } = props
  return (
    <>
      <header className="stock-heading">
        <div>
          <div className="identity">
            <h1>{d.name}</h1>
            <span className="exchange">{market(d.symbol)}</span>
            <span className="code">{d.symbol.slice(2)}</span>
            {d.paused ? (
              <span className="tag">已暂停</span>
            ) : d.stale ? (
              <span className="tag caution">非最新</span>
            ) : null}
          </div>
          <div className="stock-date">
            {d.week && (
              <>
                {b.demo ? '模拟行情' : d.week.quoteSource}
                <span>·</span>
                {stamp(d.week.quote.at, true)} 报价
              </>
            )}
            {d.busy && (
              <>
                <span>·</span> 正在刷新
              </>
            )}
          </div>
        </div>
        <div className="stock-buttons">
          {!b.demo && !d.paused && (
            <IconButton label="刷新行情" className="framed" disabled={d.busy} onClick={a.refresh}>
              <RefreshCw className={d.busy ? 'spin' : ''} />
            </IconButton>
          )}
          <ResearchButton {...props} />
          {!b.demo && <StockActions d={d} actions={a} />}
        </div>
      </header>
      {d.error && (
        <div className="notice" role="alert">
          <CircleAlert />
          {d.error}。{d.week ? '下方为上次保存的行情。' : ''}
        </div>
      )}
      {d.aiError && (
        <div className="notice" role="alert">
          <CircleAlert />
          {d.aiError}。本次更新未生效。
        </div>
      )}
      {!b.calendarKnown && !b.demo && (
        <div className="notice">
          <CircleAlert />
          暂无已核验的年度休市表，按工作日判断。过期行情会暂停预测。
        </div>
      )}
    </>
  )
}

// QuoteStrip shows unadjusted prices and units from the provider.
function QuoteStrip({ q, change }: { q: Quote; change: number }) {
  const metrics = [
    ['今开', price(q.open)],
    ['昨收', price(q.previous)],
    ['最高', price(q.high)],
    ['最低', price(q.low)],
    ['成交量', amount(q.volume, '股')],
    ['成交额', amount(q.amount)],
  ] as const
  return (
    <section aria-label="行情摘要" className="quote-strip">
      <div className={'latest ' + tone(change)}>
        <strong>{price(q.close)}</strong>
        <div>
          {q.close > 0 ? (
            <>
              {change > 0 ? <ArrowUpRight /> : change < 0 ? <ArrowDownRight /> : null}
              <span>{signed(q.close - q.previous, 2, '')}</span>
              <span>{signed(change)}</span>
            </>
          ) : (
            '暂无成交'
          )}
        </div>
      </div>
      <dl className="quote-metrics">
        {metrics.map(([label, value]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
    </section>
  )
}

// Probabilities labels every category with text in addition to color.
export function Probabilities({ p }: { p: Prob }) {
  const values = probabilities(p)
  return (
    <div className="probabilities">
      <div className="prob-labels">
        {['上涨', '震荡', '下跌'].map((v, i) => (
          <div key={v}>
            <span>
              <i />
              {v}
            </span>
            <strong>{values[i]}</strong>
          </div>
        ))}
      </div>
      <div className="prob-bar" aria-hidden="true">
        {p.map((n, i) => (
          <i key={i} style={{ flexGrow: n }} />
        ))}
      </div>
    </div>
  )
}

// Decision presents a model tendency, with an explicit unavailable state.
export function Decision({ action }: { action: string }) {
  return (
    <span className={'decision ' + (action.includes('买') ? 'buy' : action.includes('卖') ? 'sell' : '')}>
      {action}
    </span>
  )
}

// SignalCard displays the forecast horizon next to its latest output.
function SignalCard({ d, actions: a }: ViewProps) {
  const f = d.forecast
  return (
    <section className="card signal-card">
      <header>
        <h2>
          <Activity />
          走势预测
        </h2>
        <button className="link subtle" onClick={a.model}>
          模型详情
          <ChevronRight />
        </button>
      </header>
      {f.ready ? (
        <div className="signal-body">
          <div className="signal-status">
            <Decision action={f.action} />
            <span>
              {f.targetDate ? f.targetDate.slice(5).replace('-', '/') : '下一交易日'} 收盘 · ±{f.band}%
              {f.intraday ? ' · 盘中估计' : ''}
            </span>
          </div>
          <Probabilities p={f.prob} />
          <p>{f.reason}</p>
        </div>
      ) : (
        <div className="card-empty">
          {d.busy ? <Spinner /> : <Gauge />}
          <div>
            <strong>{f.action}</strong>
            <p>{f.reason}</p>
          </div>
        </div>
      )}
    </section>
  )
}

// ReportCard clearly separates a cached report from a new billable call.
function ReportCard({ b, d, actions: a }: ViewProps) {
  const report = d.report
  const active = d.forecast.ai
  return (
    <section className="card report-card">
      <header>
        <h2>
          <Sparkles />
          AI 研判
        </h2>
        {report && (
          <button className="link subtle" onClick={a.report}>
            查看全文
            <ChevronRight />
          </button>
        )}
      </header>
      {d.researching ? (
        <div className="card-empty">
          <Spinner />
          <div>
            <strong>正在联网核查</strong>
            <p>研究期间仍会更新本地走势。停止请求也可能产生费用。</p>
          </div>
        </div>
      ) : report ? (
        <div className="report-body">
          <div className="signal-status">
            <span className={'tag ' + (active ? 'active' : '')}>
              {active ? '已融合' : d.remaining > 0 ? '未融合' : '已失效'}
            </span>
            <span className="report-model">
              {b.demo ? '示例研究' : report.config.model} · {report.created.slice(11, 16)}
            </span>
          </div>
          <p>{report.findings.summary}</p>
          {!b.demo && <Sources report={report} symbol={d.symbol} compact limit={2} />}
          <div className="report-shift">
            {active ? (
              <>
                对上涨概率的影响{' '}
                <b className={tone(d.forecast.shift)}>{signed(100 * d.forecast.shift, 2, ' 个百分点')}</b>
              </>
            ) : (
              d.forecast.fusionNote || '当前仅展示本地计算结果'
            )}
          </div>
        </div>
      ) : (
        <div className="card-empty">
          <BookOpenText />
          <div>
            <strong>还没有联网研究</strong>
            <p>结合公司公告、集团动向、行业与市场预期，补充本地量价分析。</p>
            <button className="link" disabled={d.paused} onClick={a.research}>
              {b.keySet ? '预览研究请求' : '配置 AI 服务'}
              <ArrowRight />
            </button>
          </div>
        </div>
      )}
    </section>
  )
}

// Depth and valuation are based solely on the last provider snapshot.
function MarketDetails({ d }: { d: Detail }) {
  const w = d.week!,
    q = w.quote
  const metrics = [
    ['换手率', q.turnoverPct ? q.turnoverPct.toFixed(2) + '%' : '—'],
    ['市盈率', price(q.pe)],
    ['市净率', price(q.pb)],
    ['总市值', q.marketCapYi ? amount(q.marketCapYi * 1e8) : '—'],
    ['涨停价', price(q.limitUp)],
    ['跌停价', price(q.limitDown)],
  ]
  return (
    <details className="market-details">
      <summary>
        五档盘口与行情记录
        <ChevronRight />
      </summary>
      <div className="detail-content">
        <table>
          <thead>
            <tr>
              <th>买盘</th>
              <th>价格</th>
              <th>手数</th>
              <th>卖盘</th>
              <th>价格</th>
              <th>手数</th>
            </tr>
          </thead>
          <tbody>
            {q.bids.map((bid, i) => (
              <tr key={i}>
                <td>买 {i + 1}</td>
                <td>{price(bid.price)}</td>
                <td>{bid.lots || '—'}</td>
                <td>卖 {i + 1}</td>
                <td>{price(q.asks[i].price)}</td>
                <td>{q.asks[i].lots || '—'}</td>
              </tr>
            ))}
          </tbody>
        </table>
        <div>
          <dl>
            {metrics.map(([name, value]) => (
              <div key={name}>
                <dt>{name}</dt>
                <dd>{value}</dd>
              </div>
            ))}
          </dl>
          <p>
            {w.from} 至 {w.to} · {w.daily.length} 根日线 ·{' '}
            {w.minutes.reduce((a, s) => a + s.points.length, 0)} 个分钟点
          </p>
          {d.observed > 0 && <p>本机另存 {d.observed} 条报价快照，含采样时的五档盘口。仅留在本地。</p>}
          <p>
            分时来自{w.minuteSource}，日线来自{w.dailySource || '行情快照'}。周记录保留盘后数据。
          </p>
        </div>
      </div>
    </details>
  )
}

// Overview combines the real-time quote, chart and decision in one view.
export function Overview(props: ViewProps) {
  const { d } = props
  return (
    <>
      {d.week && (
        <>
          <QuoteStrip q={d.week.quote} change={d.change} />
          <Chart d={d} />
          {!!d.week.warnings.length && !d.busy && (
            <div className="data-warning">
              <CircleAlert />
              {d.week.warnings.join(' · ')}
            </div>
          )}
          {d.journalProblem && (
            <div className="data-warning" role="alert">
              <CircleAlert />
              本地逐次快照未能保存，请检查股票目录中的 quotes.jsonl 和磁盘空间。七天行情文件仍可用。
            </div>
          )}
        </>
      )}
      <div className="card-grid">
        <SignalCard {...props} />
        <ReportCard {...props} />
      </div>
      {d.week && <MarketDetails d={d} />}
    </>
  )
}

// TrendReadout reports raw technical observations without interpreting news.
function TrendReadout({ f }: { f: Forecast }) {
  const t = f.trend
  return (
    <div className="metric-grid">
      {[
        ['5 日变化', signed(t.fiveDay)],
        ['20 日变化', signed(t.twentyDay)],
        ['日波动幅度', t.volatility.toFixed(2) + '%'],
        ['预计量 / 20 日均量', t.volumeRatio.toFixed(2) + ' 倍'],
      ].map(([k, v]) => (
        <div key={k}>
          <span>{k}</span>
          <b>{v}</b>
        </div>
      ))}
    </div>
  )
}

// ModelModal exposes unblended probabilities and the actual validation score.
export function ModelModal({ b, d, close }: { b: Board; d: Detail; close: () => void }) {
  const f = d.forecast,
    m = f.metrics
  const band = f.band || b.settings.band
  const point = m
    ? String(m.point)
        .padStart(4, '0')
        .replace(/(..)(..)/, '$1:$2')
    : ''
  const threshold = b.demo ? 55 : b.settings.threshold
  return (
    <Modal title="模型详情" icon={<Activity />} close={close} kind="model-modal">
      <article className="prose">
        <h3>预测的是什么</h3>
        <p>
          比较报价日的下一交易日{f.targetDate ? '（' + f.targetDate + '）' : ''}收盘价与当前报价。超过 +{band}
          % 为上涨，低于 −{band}%
          为下跌，中间为震荡。上涨对应买入方向，下跌对应卖出方向。方向概率不等于交易盈利概率。
        </p>
        {f.ready && m ? (
          <>
            <p>
              方向概率至少达到 {threshold}%，且本地与综合方向一致、验证通过、风险可控，才显示买入或卖出倾向。
              {b.demo ? '演示使用固定的默认参数。' : ''}
            </p>
            <h3>本地量价模型</h3>
            <Probabilities p={f.local} />
            <TrendReadout f={f} />
            <p>
              {m.point === 930
                ? '开盘初期按历史开盘价训练，不使用缺乏历史对照的竞价量。'
                : m.point !== 1500
                  ? '使用历史 ' +
                    point +
                    ' 前已发生的量价数据训练，当前使用最新报价和当日累计成交量。半小时内的时差会带来误差。'
                  : f.intraday
                    ? '采用日线模型，以实时价格暂代收盘价，成交量按历史进度估计。'
                    : '使用日线模型，按最近一次收盘数据估算。'}
              {d.source} · {d.adjusted ? '前复权' : '不复权，除权除息可能影响结果'}。
            </p>
            <h3>联网信息如何影响判断</h3>
            <p>
              {f.fusionNote || '当前没有参与计算的联网研究，本地模型独立运行。'}
              {f.ai && (
                <> 上涨概率调整 {signed(f.shift * 100, 2, ' 个百分点')}，下跌概率反向调整，震荡概率不变。</>
              )}
            </p>
            {f.ai && <Probabilities p={f.prob} />}
            <p>结合研究时效、预期差、已计价比例和事件风险，最多调整 5 个百分点。云端无法直接给出交易指令。</p>
            {f.audit.days > 0 && (
              <p>
                已有 {f.audit.days} 个交易日可对照。纯量价 Brier 为 {f.audit.local.toFixed(4)}，加入研究后为{' '}
                {f.audit.combined.toFixed(4)}。
              </p>
            )}
            <h3>本地模型的滚动验证</h3>
            <p>
              {m.from} 至 {m.to}，验证 {m.tested} 条。当前训练样本共 {m.samples} 条。历史对照时刻为 {point}
              ，不包含当日未完成的数据或云端修正。
            </p>
            <div className="metric-grid three">
              <div>
                <span>模型 Brier</span>
                <b>{m.brier.toFixed(4)}</b>
              </div>
              <div>
                <span>历史频率 Brier</span>
                <b>{m.baseline.toFixed(4)}</b>
              </div>
              <div>
                <span>三分类命中率</span>
                <b>{pct(m.accuracy)}</b>
              </div>
            </div>
            <p>
              Brier 衡量概率与实际结果的差异，越小越好。未优于历史频率时保持观望。验证结果不能保证未来表现。
            </p>
            <h3>本次模型权重</h3>
            <div className="metric-grid">
              {['历史频率', '逻辑回归', '相似走势', '提升树', '波动分布'].map((v, i) => (
                <div key={v}>
                  <span>{v}</span>
                  <b>{pct(m.weights[i], 0)}</b>
                </div>
              ))}
            </div>
            <p>
              波动分布根据近期价格波动，重新估计历史涨跌落在震荡区间内外的概率。权重由更早的一段历史决定，可能为零。
            </p>
          </>
        ) : (
          <p className="notice">{f.reason}</p>
        )}
      </article>
    </Modal>
  )
}
