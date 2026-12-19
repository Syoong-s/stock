import { useState } from 'react'
import { ArrowUpRight, CircleAlert, FileJson2, FileSearch2, History, Info, Sparkles } from 'lucide-react'
import { call } from './api'
import type { Entry, Request } from './api'
import { errorMessage, pct, price, probabilities, signed, stamp, tone } from './format'
import { Feedback, Modal, Segments, Spinner, Switch } from './ui'
import { Decision, type ViewProps } from './Overview'

import { Sources } from './Sources'
import { ProbabilityHistory } from './ProbabilityHistory'

// Research renders the returned conclusion, evidence, risks and factors.
// Scores are not displayed as if they were probabilities of market events.
export function Research({ b, d, actions: a }: ViewProps) {
  const r = d.report
  if (!r)
    return (
      <section className="page-empty">
        <div className="empty-symbol">{d.researching ? <Spinner /> : <FileSearch2 />}</div>
        <h2>{d.researching ? '正在检索与核查信息' : '补充价格之外的信息'}</h2>
        <p>
          {d.researching
            ? '正在查找公司公告、集团动态、行业和市场信息。可切换股票，研究会在后台继续。'
            : '云端搜索公司、集团、行业和市场信息，分析预期差和风险。你可以先检查将要发送的提示词与本周文件。'}
        </p>
        {!d.researching && !d.paused && (
          <button className="btn primary" onClick={a.research}>
            <Sparkles />
            {b.keySet ? '预览研究请求' : '配置 AI 服务'}
          </button>
        )}
      </section>
    )
  const f = r.findings
  const sections = [
    ['公司', f.company, f.companyView],
    ['集团与股东', f.group, f.groupView],
    ['行业与上下游', f.industry, f.industryView],
    ['市场环境', f.market, f.marketView],
  ] as const
  return (
    <div className="research-view">
      <section className="research-hero">
        <div className="research-meta">
          <span className="ai-icon">
            <Sparkles />
          </span>
          <h2>{b.demo ? '示例研判' : '研究结论'}</h2>
          <span className={'tag ' + (d.forecast.ai ? 'active' : '')}>
            {d.forecast.ai ? '参与计算' : d.remaining > 0 ? '未参与计算' : '已失效'}
          </span>
          <span>
            {b.demo ? '离线演示' : r.config.model} · {stamp(r.created)}
          </span>
        </div>
        <p className="abstract">{f.summary}</p>
        {!b.demo && <Sources report={r} symbol={d.symbol} compact />}
        <div className="research-numbers">
          {[
            ['预期差', signed(f.surprise, 2, '')],
            ['已计价估计', pct(f.pricedIn, 0)],
            ['证据可信度', pct(f.confidence, 0)],
            ['事件风险', pct(f.risk, 0)],
          ].map(([label, value]) => (
            <div key={label}>
              <span>{label}</span>
              <b>{value}</b>
            </div>
          ))}
        </div>
        <div className="research-note">
          <Info />
          {d.forecast.fusionNote || '仅供回顾，当前研究没有参与计算。'}
          {d.forecast.ai && <>上涨概率变化 {signed(d.forecast.shift * 100, 2, ' 个百分点')}。</>}
          <button className="link" onClick={a.model}>
            模型详情
            <ArrowUpRight />
          </button>
        </div>
      </section>
      {!b.demo && (
        <div className="setting-row report-choice">
          <div>
            <strong>将有效研究用于这只股票的预测</strong>
            <p>关闭后只用本地量价，仍可查看研究。切换开关不会调用 API。</p>
          </div>
          <Switch label="将有效研究用于这只股票的预测" value={!d.localOnly} onChange={a.fusion} />
        </div>
      )}
      <h2>信息与预期</h2>
      <p className="explain">方向分值从 −1 到 +1，0 代表中性或证据不足。分值和可信度由 AI 估计。</p>
      <div className="factor-grid">
        {sections.map(([name, value, text]) => (
          <article className="card" key={name}>
            <header>
              <h3>{name}</h3>
              <b className={tone(value)}>{signed(value, 2, '')}</b>
            </header>
            <p>{text}</p>
          </article>
        ))}
      </div>
      <h2>风险与反证</h2>
      <dl className="thesis">
        {[
          ['催化与反证', f.catalyst],
          ['下行风险', f.riskNote],
          ['信息缺口', f.uncertainty],
          ['重新核查条件', f.invalidation],
        ].map(([name, text]) => (
          <div key={name}>
            <dt>{name}</dt>
            <dd>{text}</dd>
          </div>
        ))}
      </dl>
      {!b.demo && (
        <>
          <h2>检索来源</h2>
          <p className="explain">
            由服务商搜索工具返回。链接会在默认浏览器打开，来源列表不能保证每一项事实都已核实。
          </p>
          <Sources report={r} symbol={d.symbol} />
        </>
      )}
      <footer className="report-footer">
        研究时的报价 {price(r.reference)} 元 · 最晚有效至 {stamp(r.expires)} ·
        报价日切换、价格明显偏离或修改设置时可能提前停用
      </footer>
    </div>
  )
}

// PreviewModal freezes one snapshot across all tabs and consumes it once.
export function PreviewModal({
  request: r,
  close,
  done,
}: {
  request: Request
  close: () => void
  done: () => void
}) {
  const [tab, setTab] = useState<'about' | 'prompt' | 'file'>('about')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const week = JSON.parse(r.data)
  // submit never resends on a failed or expired preview.
  async function submit() {
    setBusy(true)
    try {
      await call('analyze', { symbol: r.symbol, digest: r.digest })
      done()
    } catch (e) {
      setError(errorMessage(e))
      setBusy(false)
    }
  }
  return (
    <Modal
      title="确认联网研究"
      icon={<Sparkles />}
      kind="preview-modal"
      close={close}
      busy={busy}
      footer={
        <>
          <span className="cost-reminder">
            <CircleAlert />
            模型与搜索可能产生费用
          </span>
          <button className="btn" disabled={busy} onClick={close}>
            取消
          </button>
          <button className="btn primary" disabled={busy || !!error} onClick={submit}>
            {busy ? <Spinner /> : <Sparkles />}发送并研究
          </button>
        </>
      }
    >
      <Segments
        label="请求预览"
        value={tab}
        onChange={setTab}
        options={
          [
            ['about', '发送内容'],
            ['prompt', '完整提示词'],
            ['file', '行情文件'],
          ] as const
        }
      />
      <Feedback text={error} />
      {tab === 'about' ? (
        <article className="prose" tabIndex={0} aria-label="发送内容说明">
          <div className="attachment">
            <FileJson2 />
            <div>
              <strong>
                {week.quote.name} · {r.filename}
              </strong>
              <small>
                {week.from} 至 {week.to} · {(new Blob([r.data]).size / 1024).toFixed(1)} KiB
              </small>
            </div>
          </div>
          <dl className="preview-details">
            <div>
              <dt>接收模型</dt>
              <dd>{r.config.model} · 深度推理与联网搜索</dd>
            </div>
            <div>
              <dt>服务地址</dt>
              <dd>{r.endpoint}</dd>
            </div>
            <div>
              <dt>报价时间</dt>
              <dd>
                {stamp(r.quoteAt, true)} · {price(r.reference)} 元
              </dd>
            </div>
            <div>
              <dt>传输方式</dt>
              <dd>
                {r.config.provider === 'dashscope' ? '完整 JSON 文件作为消息正文' : 'JSON 文件作为独立附件'}
              </dd>
            </div>
            <div>
              <dt>研究范围</dt>
              <dd>公司、集团、行业、市场、预期差与风险</dd>
            </div>
          </dl>
          <p>
            只发送本股票的七天行情文件和研究提示词。密钥仅用于鉴权。文件不含其他订阅、逐次快照日志、个人持仓或长期训练历史。
          </p>
          <div className="notice">
            <CircleAlert />
            请确认你有权向该服务传送数据。此请求可能执行多次搜索，之后刷新行情不会自动再次调用 AI。
          </div>
        </article>
      ) : (
        <pre className="raw-preview" tabIndex={0}>
          {tab === 'prompt' ? r.prompt : r.data}
        </pre>
      )}
    </Modal>
  )
}

// HistoryRow reports a realized raw price change only after the next close.
function HistoryRow({ entry: e }: { entry: Entry }) {
  const values = probabilities(e.prob)
  return (
    <tr>
      <td>{stamp(e.at)}</td>
      <td>{price(e.price)}</td>
      <td>
        <Decision action={e.action} />
      </td>
      <td className="up">{values[0]}</td>
      <td>{values[1]}</td>
      <td className="down">{values[2]}</td>
      <td title={'震荡带 ±' + e.band + '%'}>{e.ai ? '融合' : '本地'}</td>
      <td className={tone(e.outcome?.change || 0)} title={e.outcome?.date || '待下一交易日收盘'}>
        {e.outcome ? signed(e.outcome.change) : '待验证'}
      </td>
    </tr>
  )
}

// Records lets users compare timestamps, prediction classes and outcomes.
export function Records({ d, b, actions: a }: ViewProps) {
  const [filter, setFilter] = useState<'all' | 'ai' | 'closed'>('all')
  const entries = (d.log ?? [])
    .slice()
    .reverse()
    .filter((e) => filter === 'all' || (filter === 'ai' ? e.ai : e.outcome))
  return (
    <section className="records-view">
      <div className="section-heading">
        <h2>预测记录</h2>
        <Segments
          label="筛选预测记录"
          value={filter}
          onChange={setFilter}
          options={
            [
              ['all', '全部'],
              ['ai', '含 AI'],
              ['closed', '已验证'],
            ] as const
          }
        />
      </div>
      <p className="explain">每 5 分钟保留一次，判断变化和新研究也会记录。最近 200 条 · 北京时间</p>
      <ProbabilityHistory entries={entries} />
      {entries.length ? (
        <div className="history-table" tabIndex={0} role="region" aria-label="预测明细">
          <table>
            <thead>
              <tr>
                {['记录时间', '报价', '判断', '上涨', '震荡', '下跌', '模型', '次日变化'].map((label) => (
                  <th key={label}>{label}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {entries.map((e, i) => (
                <HistoryRow key={e.at + i} entry={e} />
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <div className="page-empty">
          <History />
          <h2>暂无匹配的预测记录</h2>
          <p>
            {d.forecast.ready ? '可切换筛选条件查看其他记录。' : '获得有效预测后，记录会自动保存在这里。'}
          </p>
        </div>
      )}
      <div className="report-footer">
        <span>
          次日变化按下一交易日未复权收盘价相对记录报价计算，未扣交易成本。除权、停牌和缺失数据可能影响对照。
        </span>
        {!b.demo && (
          <button className="link" onClick={a.folder}>
            打开记录目录
            <ArrowUpRight />
          </button>
        )}
      </div>
    </section>
  )
}
