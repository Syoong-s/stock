import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import {
  ChartNoAxesCombined,
  Check,
  Cloud,
  Database,
  FolderOpen,
  Laptop,
  Moon,
  Palette,
  Settings2,
  ShieldCheck,
  Sun,
  Trash2,
} from 'lucide-react'
import { call, type Board, type Config, type Provider, type Settings } from './api'
import { applyAppearance, errorMessage } from './format'
import { Choice, Feedback, Modal, Segments, Spinner, Switch } from './ui'

export type Section = 'ai' | 'quotes' | 'display' | 'data'
const sections = [
  ['ai', 'AI 服务', Cloud],
  ['quotes', '行情与预测', ChartNoAxesCombined],
  ['display', '外观', Palette],
  ['data', '数据与隐私', Database],
] as const
const presets: Record<Provider, Config> = {
  dashscope: { provider: 'dashscope', model: 'qwen-plus', baseUrl: 'https://dashscope.aliyuncs.com/api/v1' },
  openai: { provider: 'openai', model: 'gpt-5.4-mini', baseUrl: 'https://api.openai.com/v1' },
  custom: { provider: 'custom', model: '', baseUrl: '' },
}

// Row associates compact explanations with settings controls.
function Row({ name, help, children }: { name: string; help?: string; children: ReactNode }) {
  return (
    <div className="setting-row">
      <div>
        <strong>{name}</strong>
        {help && <p>{help}</p>}
      </div>
      {children}
    </div>
  )
}

// SettingsModal isolates unsaved edits, including appearance preview and
// key deletion. Existing secrets never travel from the native host to JS.
export function SettingsModal({
  b,
  initial,
  close,
  saved,
}: {
  b: Board
  initial: Section
  close: () => void
  saved: (value: Settings) => void
}) {
  const [section, setSection] = useState(initial)
  const original = useRef(b.settings).current
  const [s, set] = useState<Settings>(original)
  const [key, setKey] = useState('')
  const [remove, setRemove] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const accepted = useRef(false)
  const same = s.ai.provider === original.ai.provider && s.ai.baseUrl === original.ai.baseUrl
  const hasSaved = b.keySet && same && !remove
  useLayoutEffect(() => {
    applyAppearance(s)
  }, [s])
  useEffect(
    () => () => {
      if (!accepted.current) applyAppearance(original)
    },
    [original],
  )
  // update applies an isolated, typed partial change.
  function update(changes: Partial<Settings>) {
    set({ ...s, ...changes })
    setError('')
  }
  // config resets a draft key on endpoint changes to prevent misdelivery.
  function config(changes: Partial<Config>) {
    if (changes.baseUrl !== undefined || changes.provider) {
      setKey('')
      setRemove(false)
    }
    update({ ai: { ...s.ai, ...changes } })
  }
  // save commits settings and the optional new secret in a single transaction.
  async function save() {
    const value = {
      ...s,
      ai: { ...s.ai, model: s.ai.model.trim(), baseUrl: s.ai.baseUrl.trim().replace(/\/+$/, '') },
    }
    setBusy(true)
    try {
      await call('save', { settings: value, key, flag: remove })
      accepted.current = true
      setKey('')
      saved(value)
    } catch (e) {
      setError(errorMessage(e))
      setBusy(false)
    }
  }
  return (
    <Modal
      title="设置"
      icon={<Settings2 />}
      close={close}
      kind="settings-modal"
      busy={busy}
      footer={
        <>
          <Feedback text={error} />
          <button className="btn" disabled={busy} onClick={close}>
            取消
          </button>
          <button className="btn primary" disabled={busy} onClick={save}>
            {busy ? <Spinner /> : null}保存设置
          </button>
        </>
      }
    >
      <nav aria-label="设置分类" className="settings-nav">
        {sections.map(([id, title, Icon]) => (
          <button key={id} aria-current={section === id ? 'page' : undefined} onClick={() => setSection(id)}>
            <Icon />
            {title}
          </button>
        ))}
      </nav>
      <section className="settings-pane" key={section}>
        {section === 'ai' && (
          <>
            <h3>AI 服务</h3>
            <p>仅在你确认联网研究时调用。未配置密钥时，可以单独使用本地模型。</p>
            <Row name="服务提供商">
              <Choice
                label="服务提供商"
                value={s.ai.provider}
                options={
                  [
                    ['dashscope', '阿里云百炼'],
                    ['openai', 'OpenAI'],
                    ['custom', '自定义 Responses'],
                  ] as const
                }
                onChange={(provider) =>
                  config(provider === original.ai.provider ? original.ai : presets[provider])
                }
              />
            </Row>
            <label className="field">
              服务地址
              <input
                readOnly={s.ai.provider === 'openai'}
                spellCheck={false}
                value={s.ai.baseUrl}
                placeholder="https://api.example.com/v1"
                onChange={(e) => config({ baseUrl: e.target.value })}
              />
            </label>
            <label className="field">
              模型名称
              <input
                value={s.ai.model}
                spellCheck={false}
                placeholder="支持深度推理与网页搜索的模型"
                onChange={(e) => config({ model: e.target.value })}
              />
            </label>
            <div className="key-label">
              <label htmlFor="provider-key">API 密钥</label>
              {hasSaved && (
                <button
                  className="link danger"
                  onClick={() => {
                    setRemove(true)
                    setKey('')
                  }}
                >
                  <Trash2 />
                  移除密钥
                </button>
              )}
              {remove && (
                <button className="link" onClick={() => setRemove(false)}>
                  撤销移除
                </button>
              )}
            </div>
            <input
              type="password"
              id="provider-key"
              value={key}
              autoComplete="new-password"
              spellCheck={false}
              maxLength={4096}
              placeholder={
                remove
                  ? '保存时移除'
                  : hasSaved
                    ? '已保存，留空保持不变'
                    : import.meta.env.DEV
                      ? '开发预览仅接受 demo-key'
                      : '粘贴 API 密钥'
              }
              onChange={(e) => {
                setRemove(false)
                setKey(e.target.value)
              }}
            />
            <p className="field-tip">
              <ShieldCheck />由 Windows 当前账户加密保存。
              {b.keySet && !same ? '更换服务地址会清除原密钥。' : '已保存的密钥不会回显。'}
            </p>
            <Row name="最长使用时间" help="研报可提前失效，不自动续费。">
              <Choice
                label="最长使用时间"
                value={s.hours}
                onChange={(hours) => update({ hours })}
                options={[1, 4, 8, 12, 24, 48].map((n) => [n, n + ' 小时'] as const)}
              />
            </Row>
            <p className="field-tip">
              {s.ai.provider === 'dashscope'
                ? '使用百炼原生文本生成接口。可填写业务空间的 HTTPS 地址，以 /api/v1 结尾。模型需支持思考、联网和返回来源。'
                : '需要同时支持 Responses、JSON 附件、深度推理、web_search、来源元数据和结构化输出。仅支持 Chat Completions 的服务不可用。'}
            </p>
          </>
        )}
        {section === 'quotes' && (
          <>
            <h3>行情与预测</h3>
            {b.demo && <p>演示使用固定参数，下列设置适用于真实订阅。</p>}
            <Row name="自动刷新行情" help="启动时更新，交易时段定时刷新。">
              <Switch label="自动刷新行情" value={s.auto} onChange={(auto) => update({ auto })} />
            </Row>
            <Row name="报价刷新间隔" help="分时序列最快每分钟更新一次。">
              <Choice
                label="报价刷新间隔"
                value={s.interval}
                onChange={(interval) => update({ interval })}
                options={[15, 30, 60, 120, 300].map(
                  (n) => [n, n >= 60 ? n / 60 + ' 分钟' : n + ' 秒'] as const,
                )}
              />
            </Row>
            <Row name="震荡区间" help="相对当前报价，区间内计为震荡。">
              <Choice
                label="震荡区间"
                value={s.band}
                onChange={(band) => update({ band })}
                options={[0.3, 0.5, 1, 1.5, 2].map((n) => [n, '± ' + n + '%'] as const)}
              />
            </Row>
            <Row name="方向判断阈值" help="上涨或下跌的最低模型概率。">
              <Choice
                label="方向判断阈值"
                value={s.threshold}
                onChange={(threshold) => update({ threshold })}
                options={[50, 55, 60, 65, 70].map((n) => [n, n + '%'] as const)}
              />
            </Row>
            <div className="settings-hint">
              采用北京时间。午休、收盘后和节假日会减少或停止轮询，关闭程序后停止监控。行情可能延迟。
              <br />
              <br />
              调整震荡区间会重新训练。即使达到方向阈值，验证不足、云端冲突和高风险等情况仍会触发观望。
            </div>
          </>
        )}
        {section === 'display' && (
          <>
            <h3>外观</h3>
            <div className="theme-choices">
              {(
                [
                  ['system', '跟随系统', Laptop],
                  ['light', '浅色', Sun],
                  ['dark', '深色', Moon],
                ] as const
              ).map(([v, name, Icon]) => (
                <button key={v} aria-pressed={s.theme === v} onClick={() => update({ theme: v })}>
                  <span className={'theme-sample ' + v}>
                    <i />
                    <i />
                    <i />
                    {s.theme === v && <Check />}
                  </span>
                  <span>
                    <Icon />
                    {name}
                  </span>
                </button>
              ))}
            </div>
            <Row name="界面字体">
              <Choice
                label="界面字体"
                value={s.font}
                onChange={(font) => update({ font })}
                options={
                  [
                    ['system', '系统默认'],
                    ['yahei', '微软雅黑'],
                    ['deng', '等线'],
                    ['song', '宋体'],
                  ] as const
                }
              />
            </Row>
            <Row name="文字大小">
              <Choice
                label="文字大小"
                value={s.size}
                onChange={(size) => update({ size })}
                options={[14, 15, 16, 17, 18].map((n) => [n, n + ' px'] as const)}
              />
            </Row>
            <Row name="涨跌配色">
              <Segments
                label="涨跌配色"
                value={s.redUp ? 'red' : 'green'}
                options={
                  [
                    ['red', '红涨绿跌'],
                    ['green', '绿涨红跌'],
                  ] as const
                }
                onChange={(v) => update({ redUp: v === 'red' })}
              />
            </Row>
            <div className="settings-hint">
              实时预览　<span className="up">↑ +2.38%</span>　<span className="down">↓ −1.46%</span>
            </div>
          </>
        )}
        {section === 'data' && (
          <>
            <h3>数据与隐私</h3>
            <p>行情、研究与设置保存在当前 Windows 用户的数据目录中。更新客户端时无需搬移文件。</p>
            <div className="folder-path">{b.root}</div>
            <button className="btn" onClick={() => call('folder').catch((e) => setError(errorMessage(e)))}>
              <FolderOpen />
              打开数据目录
            </button>
            <div className="prose">
              <h3>每只股票单独保存</h3>
              <p>
                <code>week.json</code>{' '}
                最近七个自然日的日线、分钟数据与最新五档快照。休市日不补数据。公开行情不含完整逐笔委托。
              </p>
              <p>
                <code>history.json</code> 最多 600 根日线和 3,200 根半小时线，仅供本地训练。
                <br />
                <code>research.json</code> 最近一次有效的结构化研究。
                <br />
                <code>predictions.json</code> 最近 1,500 条本地预测。
              </p>
              <h3>网络与清理</h3>
              <p>
                行情请求会把股票代码发给腾讯财经和新浪财经。自动监控缺少年度休市表时会从上交所读取日历，不发送股票代码。只有确认研究后，指定服务才会收到该股票记录。请按数据源授权使用，避免转发原始数据。
              </p>
              <p>
                取消订阅时可同时删除该股记录。API 密钥可在 AI
                服务中移除。其余本地文件为可读文本，请勿分享整个目录。
              </p>
            </div>
          </>
        )}
      </section>
    </Modal>
  )
}
