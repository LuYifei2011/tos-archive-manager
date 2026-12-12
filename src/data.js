export const downloadLimit = 512 * 1024 ** 2
export const base = (p) => p.split('/').at(-1)
export const stem = (p) => base(p).replace(/(\.part0*1)?\.(tar\.(?:gz|xz|bz2|zst)|\w+)(\.001)?$/i, '')
export function bytes(n) {
  if (n < 1024) return n + ' B'
  let u = 0
  while (n >= 1024) {
    n /= 1024
    u++
  }
  return n.toFixed(n >= 100 ? 0 : 1) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][u]
}
export const clock = (s) => new Date(s).toLocaleTimeString('zh-CN', { hour12: false })
const kinds = new Map()
for (const [label, extensions] of Object.entries({
  图片: 'jpg jpeg png webp gif bmp avif',
  文本: 'txt md csv json xml log yml yaml ini js ts py go html css toml sql srt sh conf readme license',
  文档: 'pdf xlsx docx pptx xls doc ppt odt',
  影音: 'mp3 wav flac mp4 mov mkv webm',
})) {
  for (const ext of extensions.split(' ')) kinds.set(ext, label)
}
export function kind(p) {
  const ext = base(p).split('.').at(-1).toLowerCase()
  return kinds.get(ext) || '其他'
}
export const actionNames = {
  inspect: '读取目录',
  plan: '解压预览',
  extract: '提取文件',
  download: '下载',
  preview: '预览',
  create: '创建压缩包',
  verify: '核验快照',
}
export async function api(route, params = {}) {
  const csrf = document.cookie
    .split(';')
    .map((s) => s.trim())
    .find((s) => s.startsWith('X-Csrf-Token='))
    ?.slice(13)
  const r = await fetch('/v2/proxy/archive-manager/api/' + route, {
    method: 'POST',
    credentials: 'same-origin',
    redirect: 'error',
    headers: { 'Content-Type': 'application/json', ...(csrf ? { 'X-Csrf-Token': csrf } : {}) },
    body: JSON.stringify(params),
  })
  if (r.status === 401 || r.status === 403) {
    window.dispatchEvent(new Event('denied'))
    throw Error('TOS 登录已过期或应用未获授权，请重新登录后打开')
  }
  if (!r.ok) throw Error((await r.json().catch(() => null))?.error || '请求未完成（' + r.status + '）')
  if (r.headers.get('Content-Type')?.includes('octet-stream')) {
    return { blob: await r.blob(), name: decodeURIComponent(r.headers.get('X-File-Name') || 'download') }
  }
  const data = await r.json()
  if (data?.code === false || data?.is_login === false) {
    window.dispatchEvent(new Event('denied'))
    throw Error('请检查应用授权或重新登录')
  }
  return data
}

export const nameOrder = new Intl.Collator('zh-CN', { numeric: true })

// A selection is identified by both archive and inner path.
export function tree(catalog) {
  const nodes = new Map()
  const roots = []
  function ensure(p) {
    if (nodes.has(p)) return nodes.get(p)
    const i = p.lastIndexOf('/'),
      parent = i > 0 ? ensure(p.slice(0, i)) : null
    const node = {
      archive: catalog.path,
      path: p,
      id: catalog.path + '\0' + p,
      name: base(p),
      dir: true,
      size: 0,
      children: [],
      depth: parent ? parent.depth + 1 : 0,
    }
    nodes.set(p, node)
    ;(parent ? parent.children : roots).push(node)
    return node
  }
  for (const entry of catalog.entries || []) Object.assign(ensure(entry.path), entry)
  const leaves = []
  function visit(group) {
    group.sort((a, b) => Number(b.dir) - Number(a.dir) || nameOrder.compare(a.name, b.name))
    for (const node of group) {
      node.start = leaves.length
      if (node.children.length) visit(node.children)
      else leaves.push(node)
      node.end = leaves.length
      if (node.dir) node.size = node.children.reduce((sum, e) => sum + e.size, 0)
    }
  }
  visit(roots)
  return { roots, leaves }
}
