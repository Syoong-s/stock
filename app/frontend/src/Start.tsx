import { useState } from 'react'
import {
  ArrowRight,
  BookOpen,
  CircleAlert,
  CornerDownLeft,
  FolderOpen,
  MonitorPlay,
  Plus,
  Search,
  ShieldCheck,
  Trash2,
} from 'lucide-react'
import { call, type Board, type Detail, type Summary } from './api'
import { errorMessage, market, ticker } from './format'
import { Feedback, Modal, Spinner, Switch } from './ui'

type AddProps = { watch: Summary[]; onAdded: (symbol: string) => void }

// SearchInput resolves six-digit symbols in the native service and prevents
// duplicate submits. A matching existing subscription simply receives focus.
function SearchInput({
  watch,
  onAdded,
  compact = false,
  onBusy,
}: { compact?: boolean; onBusy?: (busy: boolean) => void } & AddProps) {
  const [raw, setRaw] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const value = raw.trim().toLowerCase()
  const matches = watch.filter(
    (s) =>
      s.name.toLowerCase().includes(value) ||
      s.symbol.includes(value) ||
      ticker(s.symbol).toLowerCase().includes(value),
  )
  // submit selects the exact code or a matching local name.
  async function submit() {
    if (busy) return
    const exact = matches.find((s) =>
      [s.name, s.symbol, s.symbol.slice(2), ticker(s.symbol).toLowerCase()].includes(value),
    )
    if (exact) {
      onAdded(exact.symbol)
      return
    }
    if (value && matches.length && /[^a-z0-9.]/.test(value)) {
      onAdded(matches[0].symbol)
      return
    }
    if (!value) {
      setError('请输入 6 位股票代码')
      return
    }
    setBusy(true)
    onBusy?.(true)
    setError('')
    try {
      const symbol = await call('subscribe', { symbol: value })
      onAdded(symbol)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
      onBusy?.(false)
    }
  }
  return (
    <>
      <form
        className="search-form"
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        <Search />
        <input
          data-focus
          aria-label="股票代码"
          placeholder={compact ? '输入股票代码或搜索已有订阅' : '输入 6 位股票代码，例如 600519'}
          maxLength={30}
          autoComplete="off"
          spellCheck={false}
          value={raw}
          disabled={busy}
          onChange={(e) => {
            setRaw(e.target.value)
            setError('')
          }}
        />
        <button className="btn primary" disabled={busy} type="submit">
          {busy ? (
            <>
              <Spinner />
              查询中
            </>
          ) : (
            <>
              <Plus />
              订阅
            </>
          )}
        </button>
      </form>
      <Feedback text={error} />
      {compact && matches.length > 0 ? (
        <div className="search-results">
          <h3>已有订阅</h3>
          {matches.slice(0, 10).map((s) => (
            <button key={s.symbol} disabled={busy} onClick={() => onAdded(s.symbol)}>
              <span className="exchange">{market(s.symbol)}</span>
              <b>{s.name}</b>
              <span>{ticker(s.symbol)}</span>
              <CornerDownLeft />
            </button>
          ))}
        </div>
      ) : (
        <div className="quick-start">
          <span>试填</span>
          {['600519', '000001', '920001'].map((code, i) => (
            <button
              key={code}
              disabled={busy}
              onClick={() => {
                setRaw(code)
                setError('')
              }}
            >
              {['沪', '深', '京'][i]} {code}
            </button>
          ))}
        </div>
      )}
    </>
  )
}

// Welcome is intentionally offline until the first explicit subscription.
export function Welcome({ b, added, demo }: { b: Board; added: (symbol: string) => void; demo: () => void }) {
  if (b.problem)
    return (
      <section className="welcome">
        <CircleAlert />
        <h1>暂时无法读取设置</h1>
        <p>{b.problem}</p>
        <button className="btn" onClick={() => call('folder')}>
          <FolderOpen />
          打开数据目录
        </button>
      </section>
    )
  return (
    <section className="welcome">
      <img src="/guanwei.svg" alt="" width="60" height="60" />
      <h1>从一只股票开始</h1>
      <p>订阅沪深京 A 股，让本地模型持续跟踪行情与走势。</p>
      <SearchInput watch={b.watch} onAdded={added} />
      <button className="demo-link" onClick={demo}>
        <MonitorPlay />
        先体验离线演示
        <ArrowRight />
      </button>
      <small>
        <ShieldCheck />
        行情保存在本机，联网研究需单独确认
      </small>
    </section>
  )
}

// AddModal also acts as the subscription switcher for Ctrl+K.
export function AddModal({ watch, onAdded, close }: AddProps & { close: () => void }) {
  const [busy, setBusy] = useState(false)
  return (
    <Modal title="搜索与订阅" kind="add-modal" busy={busy} close={close}>
      <SearchInput compact onBusy={setBusy} watch={watch} onAdded={onAdded} />
      <p className="caption">支持沪深 A 股与北交所 92 开头的新代码。查询会向行情服务发送股票代码。</p>
    </Modal>
  )
}

// RemoveModal keeps local files by default and makes deletion explicit.
export function RemoveModal({
  d,
  close,
  removed,
}: {
  d: Detail
  close: () => void
  removed: (warning: string | null) => void
}) {
  const [selected] = useState(d)
  const [purge, setPurge] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  // remove commits the subscription change before refreshing the board.
  async function remove() {
    setBusy(true)
    try {
      removed(await call('remove', { symbol: selected.symbol, flag: purge }))
    } catch (e) {
      setBusy(false)
      setError(errorMessage(e))
    }
  }
  return (
    <Modal
      title="取消订阅"
      icon={<Trash2 />}
      kind="remove-modal"
      close={close}
      busy={busy}
      footer={
        <>
          <button className="btn" onClick={close} disabled={busy}>
            保留订阅
          </button>
          <button className="btn destructive" disabled={busy} onClick={remove}>
            {busy ? <Spinner /> : null}
            {purge ? '取消并删除记录' : '确认取消订阅'}
          </button>
        </>
      }
    >
      <p>
        停止跟踪{' '}
        <strong>
          {selected.name}（{ticker(selected.symbol)}）
        </strong>{' '}
        的行情与预测。
      </p>
      {selected.researching && <p>正在进行的研究会停止，但服务商仍可能计费。</p>}
      <div className="setting-row">
        <div>
          <strong>同时删除这只股票的本地记录</strong>
          <p>
            {purge
              ? '会删除行情、研究和预测文件，此操作无法撤销。'
              : '保留本地文件，再次订阅时可以继续查看。'}
          </p>
        </div>
        <Switch label="同时删除本地记录" value={purge} onChange={setPurge} />
      </div>
      <Feedback text={error} />
    </Modal>
  )
}

// Guide provides an in-app first-run path for nontechnical users.
export function Guide({ close, version, demo }: { close: () => void; version: string; demo: () => void }) {
  return (
    <Modal
      title="使用指南"
      kind="guide-modal"
      icon={<BookOpen />}
      close={close}
      footer={
        <>
          <span className="version">观微 · {version}</span>
          <button className="btn" onClick={demo}>
            <MonitorPlay />
            离线演示
          </button>
          <button className="btn primary" onClick={close}>
            知道了
          </button>
        </>
      }
    >
      <article className="prose">
        <h3>1　输入代码，订阅股票</h3>
        <p>
          用左侧“搜索与订阅”添加股票，每个代码只保留一条订阅。六位代码自动识别交易所。选中列表中的股票即可查看走势，更多操作里可以暂停或取消订阅。
        </p>
        <h3>2　先看本地走势</h3>
        <p>
          无需 AI
          密钥。程序从历史量价学习并用新报价更新，估计下一交易日收盘相对当前报价上涨、震荡和下跌的概率。新股样本不足、停牌或行情过期时暂停判断。
        </p>
        <h3>3　按需加入联网研究</h3>
        <p>
          在设置里选择服务商、填入对应的 API
          密钥。选择“联网研究”，核对发送内容和接收地址。研究可能收费，有效期内可以多次使用。请打开检索来源核查重要事实。
        </p>
        <h3>4　对照后续结果</h3>
        <p>
          在“预测记录”中查看实际变化。判断没有考虑个人持仓、交易限制、费用和滑点。模型会犯错，观微不连接券商、不自动交易。
        </p>
        <div className="shortcuts">
          <kbd>Ctrl K</kbd>搜索与订阅 <kbd>Ctrl ,</kbd>设置 <kbd>Ctrl B</kbd>切换侧栏 <kbd>F5</kbd>刷新
        </div>
      </article>
    </Modal>
  )
}
