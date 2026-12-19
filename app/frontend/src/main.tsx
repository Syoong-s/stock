import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import {
  ArrowLeft,
  ChartNoAxesCombined,
  Check,
  CircleAlert,
  CircleHelp,
  Clock3,
  Copy,
  History,
  Minus,
  PanelLeft,
  Pause,
  Plus,
  RefreshCw,
  Search,
  Settings as SettingsIcon,
  Sparkles,
  Square,
  X,
} from 'lucide-react'
import { call, type Board, type Request, type Summary } from './api'
import { applyAppearance, errorMessage, market, price, signed, tone } from './format'
import { IconButton, Spinner } from './ui'
import { Sparkline } from './Chart'
import { Overview, StockHeader, ModelModal, type Actions } from './Overview'
import { Research, Records, PreviewModal } from './Research'
import { SettingsModal, type Section } from './Settings'
import { Welcome, AddModal, Guide, RemoveModal } from './Start'
import './theme.css'
import './workspace.css'
import './panes.css'
import './dialogs.css'

const pages = [
  ['overview', '行情概览', ChartNoAxesCombined],
  ['research', 'AI 研究', Sparkles],
  ['records', '预测记录', History],
] as const
type Page = (typeof pages)[number][0]
type Dialog = 'add' | 'guide' | 'remove' | 'model' | { settings: Section } | { preview: Request } | null

// WindowButtons integrates the three native Windows title-bar actions.
function WindowButtons() {
  const [maximized, setMaximized] = useState(false)
  useEffect(() => {
    const state = () => void window.runtime?.WindowIsMaximised().then(setMaximized)
    state()
    window.addEventListener('resize', state)
    return () => window.removeEventListener('resize', state)
  }, [])
  return (
    <div className="window-buttons">
      <IconButton label="最小化" onClick={() => window.runtime?.WindowMinimise()}>
        <Minus />
      </IconButton>
      <IconButton
        label={maximized ? '还原' : '最大化'}
        onClick={() => window.runtime?.WindowToggleMaximise()}
      >
        {maximized ? <Copy /> : <Square />}
      </IconButton>
      <IconButton label="关闭窗口" className="close-window" onClick={() => window.runtime?.Quit()}>
        <X />
      </IconButton>
    </div>
  )
}

// WatchRow shows signed change, quote and an unambiguous paused/stale state.
function WatchRow({ item: s, selected, select }: { item: Summary; selected: boolean; select: () => void }) {
  return (
    <button
      className={'watch-row ' + tone(s.change)}
      aria-current={selected ? 'true' : undefined}
      onClick={select}
    >
      <div className="watch-name">
        <strong>{s.name}</strong>
        <span>
          {market(s.symbol)} {s.symbol.slice(2)}
        </span>
      </div>
      <Sparkline data={s.spark} />
      <div className="watch-values">
        <strong>{price(s.last)}</strong>
        {s.paused ? (
          <span className="muted">
            <Pause />
            暂停
          </span>
        ) : s.stale ? (
          <span className="muted">待更新</span>
        ) : (
          <span>{signed(s.change)}</span>
        )}
      </div>
    </button>
  )
}

// App coordinates navigation and single-use overlays. A monotonically newer
// request supersedes old IPC responses when users switch stocks quickly.
function App() {
  const [b, setBoard] = useState<Board | null>(null)
  const [page, setPage] = useState<Page>('overview')
  const [dialog, setDialog] = useState<Dialog>(null)
  const [collapsed, setCollapsed] = useState(false)
  const [toast, setToast] = useState<{ message: string; error: boolean } | null>(null)
  const [problem, setProblem] = useState('')
  const latest = useRef(0)
  const target = useRef({ symbol: '', demo: false })
  const scroller = useRef<HTMLElement>(null)
  const d = b?.detail
  const busy = !!b?.watch.some((item) => item.busy || item.researching)
  // load keeps the selected symbol stable across a background refresh.
  const load = useCallback(async () => {
    const id = ++latest.current
    const { symbol, demo } = target.current
    try {
      const data = await call(demo ? 'demo' : 'snapshot', { symbol })
      if (id !== latest.current) return
      target.current = { symbol: data.detail?.symbol ?? '', demo: data.demo }
      setBoard(data)
      setProblem('')
    } catch (e) {
      if (id === latest.current) setProblem(errorMessage(e))
    }
  }, [])
  useEffect(() => {
    void load()
  }, [load])
  useEffect(() => {
    if (!b || b.demo) return
    const timer = window.setTimeout(load, busy ? 750 : 5000)
    return () => window.clearTimeout(timer)
  }, [load, b, busy])
  useLayoutEffect(() => {
    if (b && !(typeof dialog === 'object' && dialog && 'settings' in dialog)) applyAppearance(b.settings)
  }, [b, dialog])
  useEffect(() => {
    scroller.current?.scrollTo(0, 0)
  }, [d?.symbol, page])
  useEffect(() => {
    if (!toast) return
    const timer = window.setTimeout(() => setToast(null), toast.error ? 6500 : 3200)
    return () => window.clearTimeout(timer)
  }, [toast])
  // select explicitly moves between the isolated example and the real workspace.
  function select(symbol: string, demo = false) {
    target.current = { symbol, demo }
    setPage('overview')
    setDialog(null)
    void load()
  }
  // message reports native failures without using browser alert prompts.
  function message(message: string, error = false) {
    setToast({ message, error })
  }
  // perform refreshes all visible state after a successful mutation.
  async function perform(operation: Promise<unknown>, success?: string) {
    try {
      await operation
      if (success) message(success)
      await load()
    } catch (e) {
      message(errorMessage(e), true)
    }
  }
  // openResearch fetches a fresh, immutable preview before confirmation.
  async function openResearch() {
    if (!b || !d || b.demo) return
    if (!b.keySet) {
      setDialog({ settings: 'ai' })
      return
    }
    try {
      const preview = await call('preview', { symbol: d.symbol })
      if (target.current.symbol === d.symbol) setDialog({ preview })
    } catch (e) {
      message(errorMessage(e), true)
    }
  }
  useEffect(() => {
    const keydown = (e: KeyboardEvent) => {
      if (e.isComposing || document.querySelector('dialog[open]')) return
      if (e.ctrlKey && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setDialog('add')
      }
      if (e.ctrlKey && e.key === ',') {
        e.preventDefault()
        setDialog({ settings: 'ai' })
      }
      if (e.ctrlKey && e.key.toLowerCase() === 'b') {
        e.preventDefault()
        setCollapsed((v) => !v)
      }
      if (e.key === 'F5') {
        e.preventDefault()
        if (!b?.demo && d && !d.paused) void perform(call('refresh', { symbol: d.symbol }))
      }
    }
    window.addEventListener('keydown', keydown)
    return () => window.removeEventListener('keydown', keydown)
  })
  if (!b)
    return (
      <div className="loading">
        {problem ? (
          <>
            <CircleAlert />
            {problem}
            <button className="btn" onClick={load}>
              重试
            </button>
          </>
        ) : (
          <>
            <Spinner />
            正在打开观微
          </>
        )}
      </div>
    )
  const actions: Actions = {
    add: () => setDialog('add'),
    refresh: () => {
      if (d) void perform(call('refresh', { symbol: d.symbol }))
    },
    pause: () => {
      if (d)
        void perform(
          call('pause', { symbol: d.symbol, flag: !d.paused }),
          d.paused ? '已恢复监控' : '已暂停监控',
        )
    },
    fusion: () => {
      if (d && !b.demo)
        void perform(
          call('fusion', { symbol: d.symbol, flag: d.localOnly }),
          d.localOnly ? '已允许使用有效研究' : '只用量价数据，保留研究供阅读',
        )
    },
    remove: () => setDialog('remove'),
    folder: () => void perform(call('folder', { symbol: d?.symbol })),
    model: () => setDialog('model'),
    report: () => setPage('research'),
    research: () => void openResearch(),
    cancel: () => void perform(call('cancel', { symbol: d?.symbol }), '已停止研究，服务商可能已计费'),
  }
  const close = () => setDialog(null)
  const demo = () => select('', true)
  const collapse = (
    <IconButton label={collapsed ? '展开侧栏' : '收起侧栏'} onClick={() => setCollapsed(!collapsed)}>
      <PanelLeft />
    </IconButton>
  )
  const isLive = ['交易中', '开盘竞价', '收盘竞价'].includes(b.phase)
  return (
    <div className={'shell' + (collapsed ? ' collapsed' : '')}>
      {!collapsed && (
        <aside className="sidebar">
          <div className="brand drag">
            <img src="/guanwei.svg" width="28" height="28" alt="" />
            <b>观微</b>
            {collapse}
          </div>
          <button className="add-trigger" onClick={actions.add}>
            <Search />
            <span>搜索与订阅</span>
            <kbd>Ctrl K</kbd>
          </button>
          {b.demo && (
            <button className="leave-demo" onClick={() => select('')}>
              <ArrowLeft />
              退出离线演示
            </button>
          )}
          <div className="watch-heading">
            <span>
              {b.demo ? '演示股票' : '我的订阅'} <small>{b.watch.length}</small>
            </span>
            {b.watch.length > 0 && !b.demo && (
              <IconButton
                label="刷新全部行情"
                disabled={b.watch.some((s) => s.busy) || b.watch.every((s) => s.paused)}
                onClick={() => void perform(call('refresh'))}
              >
                <RefreshCw />
              </IconButton>
            )}
            <IconButton label="新增订阅" onClick={actions.add}>
              <Plus />
            </IconButton>
          </div>
          <nav className="watchlist" aria-label="股票订阅">
            {b.watch.map((item) => (
              <WatchRow
                key={item.symbol}
                item={item}
                selected={item.symbol === d?.symbol}
                select={() => select(item.symbol, b.demo)}
              />
            ))}
            {b.watch.length === 0 && <p>还没有订阅的股票</p>}
          </nav>
          <div className="sidebar-bottom">
            <button onClick={() => setDialog('guide')}>
              <CircleHelp />
              使用指南
            </button>
            <button onClick={() => setDialog({ settings: 'ai' })}>
              <SettingsIcon />
              设置<kbd>Ctrl ,</kbd>
            </button>
          </div>
        </aside>
      )}
      <div className="workspace">
        <header className="titlebar drag">
          {collapsed && (
            <>
              {collapse}
              <IconButton label="搜索与订阅" onClick={actions.add}>
                <Search />
              </IconButton>
            </>
          )}
          {d ? (
            <nav className="pages" aria-label="个股页面">
              {pages.map(([v, name, Icon]) => (
                <button key={v} aria-current={v === page ? 'page' : undefined} onClick={() => setPage(v)}>
                  <Icon />
                  {name}
                </button>
              ))}
            </nav>
          ) : (
            <span className="title-empty">个股研究</span>
          )}
          <div className="title-space" />
          {b.demo ? (
            <button className="demo-badge" onClick={() => select('')}>
              离线演示
              <X />
            </button>
          ) : (
            <div className="phase">
              <i className={isLive ? 'live' : ''} />
              {b.phase}
              <span>北京时间</span>
            </div>
          )}
          {collapsed && (
            <IconButton label="设置" onClick={() => setDialog({ settings: 'ai' })}>
              <SettingsIcon />
            </IconButton>
          )}
          <WindowButtons />
        </header>
        <main ref={scroller} className={d ? 'content' : 'start-content'}>
          {problem && (
            <div className="notice">
              <CircleAlert />
              {problem}
              <button className="link" onClick={load}>
                重试
              </button>
            </div>
          )}
          {d ? (
            <div className="page" key={d.symbol}>
              <StockHeader d={d} b={b} actions={actions} />
              {page === 'overview' ? (
                <Overview d={d} b={b} actions={actions} />
              ) : page === 'research' ? (
                <Research d={d} b={b} actions={actions} />
              ) : (
                <Records d={d} b={b} actions={actions} />
              )}
              <div className="page-foot">
                <Clock3 />
                {b.demo
                  ? '虚构股票与合成行情，仅供演示'
                  : d.paused
                    ? '该股票已暂停监控'
                    : b.settings.auto
                      ? '交易时段每 ' + b.settings.interval + ' 秒刷新'
                      : '自动刷新已关闭'}
                <span>·</span>仅供研究，不构成投资建议
              </div>
            </div>
          ) : (
            <Welcome b={b} added={select} demo={demo} />
          )}
        </main>
      </div>
      {toast && (
        <div className={'toast' + (toast.error ? ' error' : '')} role={toast.error ? 'alert' : 'status'}>
          {toast.error ? <CircleAlert /> : <Check />}
          {toast.message}
          <IconButton label="关闭消息" onClick={() => setToast(null)}>
            <X />
          </IconButton>
        </div>
      )}
      {dialog === 'add' && <AddModal watch={b.demo ? [] : b.watch} close={close} onAdded={select} />}
      {dialog === 'guide' && <Guide version={b.version} close={close} demo={demo} />}
      {dialog === 'model' && d && <ModelModal b={b} d={d} close={close} />}
      {dialog === 'remove' && d && (
        <RemoveModal
          d={d}
          close={close}
          removed={(warning) => {
            select('')
            message(warning || '已取消订阅', !!warning)
          }}
        />
      )}
      {dialog &&
        typeof dialog === 'object' &&
        ('settings' in dialog ? (
          <SettingsModal
            b={b}
            initial={dialog.settings}
            close={close}
            saved={(settings) => {
              setBoard({ ...b, settings })
              close()
              message('设置已保存')
              void load()
            }}
          />
        ) : (
          <PreviewModal
            request={dialog.preview}
            close={() => {
              close()
              void call('cancel', { symbol: dialog.preview.symbol })
            }}
            done={() => {
              close()
              setPage('research')
              void load()
            }}
          />
        ))}
    </div>
  )
}

createRoot(document.getElementById('root')!).render(<App />)
