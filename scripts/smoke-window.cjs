// Run with Chrome and playwright-core available on NODE_PATH. All responses
// are local. The parent receives pointer events over the top of the iframe,
// just as the TOS window manager does.
const { chromium } = require('playwright-core')
const path = require('node:path')
const assert = require('node:assert/strict')

async function run() {
  const browser = await chromium.launch({ channel: 'chrome' })
  try {
    const page = await browser.newPage()
    page.setDefaultTimeout(4000)
    const entries = ['a.zip', 'b.zip'].map((name) => ({
      name,
      archive: true,
      path: '/Volume1/test/' + name,
      size: 120,
    }))
    let cancelled = false
    await page.route('**/*', (route) => {
      const p = new URL(route.request().url()).pathname
      if (p === '/')
        return route.fulfill({
          contentType: 'text/html',
          body: `<!doctype html><style>body{margin:0}iframe{border:0;display:block;width:100vw;height:100vh}
          header{position:absolute;inset:0 0 auto;height:41px}</style>
          <iframe src="/archive-manager/"></iframe><header></header>`,
        })
      if (p.endsWith('/api/list')) return route.fulfill({ json: { entries } })
      if (p.endsWith('/api/run'))
        return route.fulfill({
          json: path.basename(route.request().postDataJSON().input.sources[0].path),
        })
      if (p.endsWith('/api/status')) {
        const first = route.request().postDataJSON().id === 'a.zip'
        return route.fulfill({
          json: first ? { done: true } : cancelled ? { error: '已取消' } : { message: '读取 b.zip' },
        })
      }
      if (p.endsWith('/api/result'))
        return route.fulfill({
          json: [{ path: entries[0].path, entries: [{ path: 'hello.txt', size: 5, dir: false }] }],
        })
      if (p.endsWith('/api/cancel')) {
        cancelled = true
        return route.fulfill({ json: true })
      }
      if (p.endsWith('/api/release')) return route.fulfill({ json: true })
      if (p.endsWith('/api/tasks')) return route.fulfill({ json: { jobs: [], watches: [] } })
      if (p.startsWith('/archive-manager/'))
        return route.fulfill({
          path: path.join(__dirname, '../web', p.slice('/archive-manager/'.length) || 'index.html'),
        })
      return route.abort()
    })
    await page.goto('http://127.0.0.1/')
    const frame = page.frameLocator('iframe')
    const click = (name) => frame.getByRole('button', { name, exact: true }).click()
    // Hold the second read open until cancelled. Keep the old directory usable afterward.
    await frame.getByRole('button', { name: /a.zip/ }).click()
    const chosen = frame.getByLabel('选择 hello.txt')
    await chosen.check()
    const next = frame.getByRole('button', { name: /b.zip/ })
    const boxes = () =>
      Promise.all([next, frame.getByLabel('搜索包内文件名或路径'), chosen].map((el) => el.boundingBox()))
    const before = await boxes()
    await next.click()
    await frame.getByText('读取 b.zip').waitFor()
    assert.deepEqual(await boxes(), before)
    await click('取消任务')
    await frame.getByText('读取 b.zip').waitFor({ state: 'hidden' })
    assert.ok(await chosen.isChecked())
    assert.deepEqual(await boxes(), before)
    console.log('Archive rows and search field stable during read and cancellation')
    for (const [width, height] of [
      [1160, 720],
      [620, 360],
      [393, 760],
    ]) {
      await page.setViewportSize({ width, height })
      await click('创建压缩包')
      await frame.getByLabel('压缩包名称').waitFor()
      await click('目录监控')
      await click('新建监控')
      await click('关闭')
      await click('浏览与提取')
      for (const name of ['任务', '帮助']) {
        await click(name)
        await click('关闭')
      }
      console.log('Window controls usable:', width, height)
    }
  } finally {
    await browser.close()
  }
}
run().catch((error) => {
  console.error(error)
  process.exitCode = 1
})
