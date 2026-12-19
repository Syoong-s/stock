import { test, expect, type Page, type Locator } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import type { Board, Settings } from '../src/api'

const origin = 'http://127.0.0.1:5173'
const initial: Settings = {
  ai: { provider: 'dashscope', baseUrl: 'https://dashscope.aliyuncs.com/api/v1', model: 'qwen-plus' },
  auto: true,
  interval: 30,
  hours: 8,
  band: 0.5,
  threshold: 55,
  redUp: true,
  theme: 'system',
  size: 15,
  font: 'system',
}

// command resets the isolated preview between cases, never a real profile.
async function command(page: Page, action: string, input: object = {}) {
  const result = await page.request.post('/__preview', {
    headers: { Origin: origin },
    data: { action, input },
  })
  expect(result.ok()).toBeTruthy()
  return result.json()
}

// button finds a control by its visible or screen-reader name.
function button(parent: Page | Locator, name: string) {
  return parent.getByRole('button', { name, exact: true })
}
// shot produces optional review captures without affecting pass/fail logic.
async function shot(page: Page, name: string) {
  if (!process.env.GUANWEI_SHOTS) return
  await page.mouse.move(1, 1)
  await page.waitForTimeout(120)
  await page.screenshot({ path: process.env.GUANWEI_SHOTS + '/' + name + '.png' })
}

// layout verifies visible panel and dropdown bounds and detects horizontal
// clipping. Vertical scrolling inside a modal body is expected on laptops.
async function layout(page: Page, dialog?: string) {
  if (dialog) await expect(page.getByRole('dialog', { name: dialog })).toBeVisible()
  await page.evaluate(
    () => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))),
  )
  const problems = await page.evaluate(() => {
    const issues: string[] = []
    const panels = document.querySelectorAll<HTMLElement>(
      '.shell,.sidebar,.workspace,.titlebar,.content,.page,.card,.quote-strip,.chart-controls,.modal[open],.modal-frame,.modal-body,.settings-pane,.choice-list:popover-open,.modal-actions,.prob-labels,.search-form',
    )
    for (const el of panels) {
      const r = el.getBoundingClientRect()
      if (!r.width || !r.height) continue
      if (r.left < -1 || r.right > innerWidth + 1 || el.scrollWidth > el.clientWidth + 2)
        issues.push(el.className + ' ' + [r.x, r.width, el.clientWidth, el.scrollWidth])
      if (el.matches('dialog,.choice-list,.modal-actions') && (r.top < -1 || r.bottom > innerHeight + 1))
        issues.push(el.className + ' vertical bounds')
    }
    return issues
  })
  expect(problems).toEqual([])
}

// assertAccessibility reports precise WCAG failures in the current view.
async function assertAccessibility(page: Page) {
  const result = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze()
  const serious = result.violations.filter((v) => v.impact === 'critical' || v.impact === 'serious')
  expect(
    serious.map((v) => ({ id: v.id, targets: v.nodes.slice(0, 6).map((n) => [n.target, n.failureSummary]) })),
  ).toEqual([])
}

// add uses the visible subscription form and waits for model publication.
async function add(page: Page, code: string) {
  if (!(await page.locator('.welcome').isVisible())) await page.keyboard.press('Control+k')
  const box = page.getByRole('textbox', { name: '股票代码' })
  await box.fill(code)
  await box.press('Enter')
  await expect(page.locator('.identity .code')).toHaveText(code.slice(0, 6))
  await expect(page.locator('.signal-body')).toBeVisible({ timeout: 15000 })
}

// settings navigates by keyboard to exercise the same route on all layouts.
async function settings(page: Page, section: string) {
  await page.keyboard.press('Control+,')
  const modal = page.getByRole('dialog', { name: '设置' })
  await button(modal, section).click()
  return modal
}

// choose exercises keyboard-independent popup selection and placement.
async function choose(page: Page, label: string, option: string) {
  await page.getByRole('combobox', { name: label }).click()
  await expect(page.getByRole('listbox', { name: label })).toBeVisible()
  await layout(page, '设置')
  await page.getByRole('option', { name: option, exact: true }).click()
}

test.beforeEach(async ({ page }) => {
  const b: Board = await command(page, 'snapshot')
  for (const item of b.watch) await command(page, 'remove', { symbol: item.symbol, flag: true })
  await command(page, 'save', { settings: initial, flag: true })
  await page.goto('/')
  await expect(page.locator('.welcome')).toBeVisible()
})

test('subscribe, validate, pause, resume, search, remove and restore focus', async ({ page }) => {
  const field = page.getByRole('textbox', { name: '股票代码' })
  await field.fill('123')
  await button(page, '订阅').click()
  await expect(page.getByRole('alert')).toContainText('6 位')
  await field.fill('600999')
  await field.press('Enter')
  await expect(page.getByRole('alert')).toContainText('不可用')
  await add(page, '000001')
  await add(page, '920001')
  await expect(page.locator('.watch-row')).toHaveCount(2)
  await add(page, '000001')
  await expect(page.locator('.watch-row')).toHaveCount(2)
  await button(page, '更多操作').click()
  await button(page, '暂停监控').click()
  await expect(page.locator('.signal-card')).toContainText('暂停')
  await button(page, '恢复监控').click()
  await expect(page.locator('.signal-card .prob-bar')).toBeVisible()
  await page.reload()
  await expect(page.locator('.watch-row')).toHaveCount(2)
  await page.keyboard.press('Control+b')
  await expect(page.locator('.sidebar')).toHaveCount(0)
  await page.keyboard.press('Control+b')
  await button(page, '更多操作').click()
  await button(page, '取消订阅').click()
  await page.getByRole('switch', { name: '同时删除本地记录' }).click()
  await button(page, '取消并删除记录').click()
  await expect(page.locator('.watch-row')).toHaveCount(1)
  await expect(page.locator('.identity .code')).toHaveText('920001')
})

test('provider change, masked key, consent, AI fusion, history and expiry controls', async ({ page }) => {
  let requests = 0
  page.on('request', (r) => {
    if (r.url().endsWith('/__preview') && r.postDataJSON().action === 'analyze') requests++
  })
  await add(page, '000001')
  await button(page, '联网研究').click()
  await choose(page, '服务提供商', 'OpenAI')
  await expect(page.getByLabel('模型名称')).toHaveValue('gpt-5.4-mini')
  await choose(page, '服务提供商', '阿里云百炼')
  const key = page.getByLabel('API 密钥')
  await key.fill('demo-key')
  await button(page, '保存设置').click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(page.locator('.report-card')).toContainText('预览研究请求')
  await button(page, '联网研究').click()
  await button(page, '完整提示词').click()
  await expect(page.locator('pre')).toContainText('预期')
  await button(page, '行情文件').click()
  const data = JSON.parse(await page.locator('pre').innerText())
  expect(data.quote.symbol).toBe('sz000001')
  expect(data.minutes).toHaveLength(5)
  await button(page, '取消').click()
  expect(requests).toBe(0)
  await button(page, '联网研究').click()
  await button(page, '发送并研究').click()
  await expect(page.locator('.research-hero')).toContainText('参与计算', { timeout: 10000 })
  await expect(page.locator('.source-grid button')).toHaveCount(2)
  const toggle = page.getByRole('switch', { name: '将有效研究用于这只股票的预测' })
  await toggle.click()
  await expect(toggle).not.toBeChecked()
  await expect(page.locator('.research-hero')).toContainText('未参与计算')
  await toggle.click()
  await expect(toggle).toBeChecked()
  await expect(page.locator('.research-hero .tag')).toHaveText('参与计算')
  await assertAccessibility(page)
  await button(page, '刷新行情').click()
  await button(page, '预测记录').click()
  await button(page, '含 AI').click()
  await expect(page.locator('tbody')).toContainText('融合')
  expect(requests).toBe(1)
  await settings(page, 'AI 服务')
  await expect(key).toHaveValue('')
  await button(page, '移除密钥').click()
  await button(page, '保存设置').click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect.poll(async () => ((await command(page, 'snapshot')) as Board).keySet).toBeFalsy()
})

test('demo isolation, candle chart, accessible tools and theme rollback', async ({ page }) => {
  await shot(page, 'welcome')
  await button(page, '先体验离线演示').click()
  await expect(page.locator('.watch-row')).toHaveCount(5)
  await layout(page)
  await shot(page, 'overview')
  await page.emulateMedia({ colorScheme: 'dark' })
  await shot(page, 'overview-dark')
  await page.emulateMedia({ colorScheme: 'light' })
  await page.locator('.plot').focus()
  await page.keyboard.press('ArrowLeft')
  await expect(page.locator('.chart-tip')).toBeVisible()
  await button(page, '日 K 线').click()
  await expect(button(page, '近三月')).toHaveAttribute('aria-pressed', 'true')
  await expect(page.locator('.chart-svg rect')).toHaveCount(130)
  await button(page, '近一年').click()
  await expect(page.locator('.chart-svg rect')).toHaveCount(500)
  await button(page, '分时').click()
  await button(page, 'AI 研究').click()
  await layout(page)
  await shot(page, 'research')
  await button(page, '预测记录').click()
  await expect(page.locator('.prob-history')).toBeVisible()
  await layout(page)
  await shot(page, 'records')
  await button(page, '下跌').click()
  await page.locator('.history-lines').focus()
  const finalTime = await page.locator('.history-legend time').innerText()
  await page.keyboard.press('ArrowLeft')
  await expect(page.locator('.history-legend time')).not.toHaveText(finalTime)
  await page.keyboard.press('Escape')
  await expect(page.locator('.history-legend time')).toHaveText(finalTime)
  await button(page, '行情概览').click()
  const pane = await settings(page, '外观')
  await button(pane, '深色').click()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
  await choose(page, '文字大小', '18 px')
  await button(pane, '取消').click()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'system')
  await button(page, '退出离线演示').click()
  await expect(page.locator('.welcome')).toBeVisible()
  expect(((await command(page, 'snapshot')) as Board).watch).toHaveLength(0)
})

for (const [theme, width, height, size] of [
  ['light', 1280, 836, 15],
  ['dark', 820, 540, 18],
  ['dark', 1440, 900, 16],
  ['light', 1024, 640, 18],
  ['light', 760, 440, 18],
] as const) {
  test('every overlay · ' + theme + ' ' + width + '×' + height + ' at ' + size + 'px', async ({ page }) => {
    const prefix = theme + '-' + width + '-'
    await page.setViewportSize({ width, height })
    await command(page, 'save', { key: 'demo-key', settings: { ...initial, theme, size } })
    await page.reload()
    await expect(page.locator('.welcome')).toBeVisible()
    await layout(page)
    await add(page, '000001')
    await layout(page)
    await shot(page, prefix + 'stock')
    const check = async (title: string, name: string) => {
      await layout(page, title)
      await shot(page, prefix + name)
      if (width === 1280 || width === 820) await assertAccessibility(page)
    }
    await button(page, '新增订阅').click()
    await check('搜索与订阅', 'subscribe')
    await page.keyboard.press('Escape')
    await button(page, '使用指南').click()
    await check('使用指南', 'guide')
    await button(page, '知道了').click()
    await button(page, '展开图表').click()
    await check('云川科技 · 价格走势', 'chart')
    await page.keyboard.press('Escape')
    await button(page, '模型详情').click()
    await check('模型详情', 'model')
    const article = page.getByRole('region', { name: '模型详情正文' })
    await expect(article).toBeFocused()
    await article.press('End')
    await expect(page.getByText('本次模型权重')).toBeInViewport()
    await page.keyboard.press('Escape')
    await button(page, '更多操作').click()
    await shot(page, prefix + 'menu')
    await button(page, '取消订阅').click()
    await check('取消订阅', 'remove')
    await button(page, '保留订阅').click()
    const panel = await settings(page, 'AI 服务')
    await check('设置', 'ai')
    await choose(page, '最长使用时间', '12 小时')
    await button(panel, '行情与预测').click()
    await check('设置', 'quotes')
    for (const [label, option] of [
      ['报价刷新间隔', '1 分钟'],
      ['方向判断阈值', '60%'],
      ['震荡区间', '± 1%'],
    ])
      await choose(page, label, option)
    await button(panel, '外观').click()
    await check('设置', 'appearance')
    await choose(page, '界面字体', '等线')
    await button(panel, '数据与隐私').click()
    await check('设置', 'privacy')
    await button(panel, '取消').click()
    await button(page, '联网研究').click()
    await check('确认联网研究', 'review')
    await button(page, '完整提示词').click()
    await check('确认联网研究', 'prompt')
    await button(page, '行情文件').click()
    await check('确认联网研究', 'file')
    await expect(page.locator('.cost-reminder')).toBeInViewport({ ratio: 1 })
    await button(page, '取消').click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await expect(button(page, '联网研究')).toBeFocused()
  })
}

test('keyboard list navigation, failed settings and retained data are reversible', async ({ page }) => {
  await add(page, '000001')
  await settings(page, 'AI 服务')
  const provider = page.getByRole('combobox', { name: '服务提供商' })
  await provider.focus()
  await page.keyboard.press('ArrowDown')
  await page.keyboard.press('ArrowDown')
  await page.keyboard.press('Enter')
  await expect(provider).toHaveText('OpenAI')
  await page.getByLabel('模型名称').clear()
  await button(page, '保存设置').click()
  await expect(page.getByRole('alert')).toContainText('模型名称')
  await expect(page.getByRole('dialog')).toBeVisible()
  await provider.click()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('listbox')).toHaveCount(0)
  await expect(page.getByRole('dialog')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await button(page, '更多操作').click()
  await button(page, '取消订阅').click()
  await expect(page.getByRole('switch')).not.toBeChecked()
  await button(page, '确认取消订阅').click()
  await expect(page.locator('.welcome')).toBeVisible()
  await add(page, '000001')
  await expect(page.locator('.watch-row')).toHaveCount(1)
})

test('main and settings surfaces expose keyboard and accessible labels', async ({ page }) => {
  await assertAccessibility(page)
  await add(page, '000001')
  await assertAccessibility(page)
  await settings(page, '外观')
  await assertAccessibility(page)
})
