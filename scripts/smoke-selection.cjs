// Run after npm run build, with Chrome, playwright-core and build/acceptance-kit.zip.
// Use a real local server so order, hidden selections and write destinations are checked on disk.
const { chromium } = require('playwright-core')
const assert = require('node:assert/strict')
const { spawn, execFileSync } = require('node:child_process')
const { once } = require('node:events')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { createInterface } = require('node:readline')

async function exercise(page, root) {
  const button = (name, scope = page) =>
    scope.getByRole('button', { name, exact: typeof name === 'string' })
  const click = (name, scope) => button(name, scope).click()
  const label = (name) => page.getByLabel(name, { exact: true })
  await click('压缩包')
  for (const name of ['设计素材.zip', '季度报告.tar.gz']) await label('批量选择 ' + name).check()
  await click('跨包搜索')
  await label('选择 设计素材/海岸.png').check()
  await label('搜索包内文件名或路径').fill('交付/清单')
  await label('选择全部匹配项').check()
  await click(/按大小排序/)
  await click(/按大小排序/)
  const source = label('来源压缩包')
  await source.selectOption({ index: 1 })
  await click('查看已选')
  await label('选择 设计素材/海岸.png').click()
  await click('返回列表')
  assert.equal(await source.evaluate((el) => el.selectedIndex), 1)

  // Sort smaller files first. The first archive must still win the original filename.
  await click('提取所选')
  await label('每个包使用独立子目录').uncheck()
  await label('新目录名称').fill('合并')
  await click('预览解压')
  await label('仅看重名').check()
  await label('搜索解压路径').fill('(2)')
  await page.getByText('交付/清单 (2).txt').waitFor()
  await click('确认提取')
  await click('完成')
  const output = path.join(root, '压缩包', '合并')
  assert.deepEqual(fs.readdirSync(output), ['交付'])
  assert.equal(fs.readFileSync(path.join(output, '交付/清单.txt'), 'utf8'), '季度报告 · 预算与支出\n')
  assert.equal(fs.readFileSync(path.join(output, '交付/清单 (2).txt'), 'utf8'), '设计素材 · 海岸系列\n')

  // Only add missing matches. A cancelled watch must not redirect the pending archive.
  await click('创建压缩包')
  await click('添加 设计素材.zip')
  await label('设计素材.zip 包内路径').fill('图稿.zip')
  await page.getByTitle('筛选文件').click()
  await label('按名称筛选当前目录').fill('.zip')
  await click('批量添加')
  await label('压缩包名称').fill('新建')
  const picker = page.getByRole('dialog', { name: '选择目录' })
  await click('选择目录')
  await picker.getByTitle('上一级').click()
  await click('输出', picker)
  await click('选择当前目录', picker)
  await click('目录监控')
  await click('新建监控')
  await click('选择来源目录以外的位置')
  await click('选择当前目录', picker)
  await click('关闭')
  await click('创建压缩包')
  await click('开始创建')
  await button('打开目录').waitFor()
  const file = path.join(root, '输出', '新建', '新建.zip')
  execFileSync('python3', [
    '-c',
    `import zipfile,sys
with zipfile.ZipFile(sys.argv[1]) as z:
    assert sorted(z.namelist()) == ['图稿.zip', '旧档.zip']`,
    file,
  ])
}

async function run() {
  process.chdir(path.join(__dirname, '..'))
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'archive-selection-'))
  const root = path.join(dir, '归档验收包')
  const bin = path.join(dir, 'server')
  let server, browser
  try {
    execFileSync('python3', ['-m', 'zipfile', '-e', 'build/acceptance-kit.zip', dir])
    execFileSync('go', ['build', '-o', bin, './server'])
    server = spawn(bin, ['--files-root', root, '--port', '0'])
    const [line] = await once(createInterface({ input: server.stderr }), 'line', {
      signal: AbortSignal.timeout(10000),
    })
    const address = line.match(/127\.0\.0\.1:\d+/)?.[0]
    assert.ok(address, line)
    browser = await chromium.launch({ channel: 'chrome' })
    const page = await browser.newPage()
    page.setDefaultTimeout(8000)
    await page.goto('http://' + address)
    await exercise(page, root)
    console.log('Verified selected files, conflict order, bulk creation and separate destinations')
  } finally {
    await browser?.close()
    if (server?.kill()) await once(server, 'exit')
    fs.rmSync(dir, { recursive: true, force: true })
  }
}
run().catch((error) => {
  console.error(error)
  process.exitCode = 1
})
