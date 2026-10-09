// navprefs —— 侧边栏菜单偏好（P7，PLUGIN-CONSOLE-DESIGN §2.1）。
// 本机 localStorage 存储；容错：损坏重置、未知 type 丢弃、新 type 追加尾部。

const KEY = 'roomillo.nav.v1'

export function loadPrefs() {
  try {
    const p = JSON.parse(localStorage.getItem(KEY) ?? '{}')
    const arr = (v) => (Array.isArray(v) ? v.filter((x) => typeof x === 'string') : [])
    return {
      order: arr(p.order),
      pinned: arr(p.pinned),
      collapsed: p.collapsed && typeof p.collapsed === 'object' ? p.collapsed : {},
      labels: p.labels && typeof p.labels === 'object' ? p.labels : {}
    }
  } catch {
    return { order: [], pinned: [], collapsed: {}, labels: {} }
  }
}

export function savePrefs(p) {
  try {
    localStorage.setItem(KEY, JSON.stringify(p))
  } catch {
    /* 存储不可用（隐私模式）——菜单偏好退化为内存态 */
  }
}

// applyPrefs：按偏好把应用清单切成 置顶/全部 两区（order 为全局顺序，pinned 是集合）。
// 未知 type（已卸载）自然丢弃；新 type（order 里没有）追加尾部——绝不自动置顶。
export function applyPrefs(apps, prefs) {
  const byType = new Map(apps.map((a) => [a.type, a]))
  const pick = (list) => list.map((t) => byType.get(t)).filter(Boolean)
  const pinned = pick(prefs.pinned)
  const pinnedSet = new Set(prefs.pinned)
  const seen = new Set([...prefs.pinned, ...prefs.order])
  const orderedRest = [...pick(prefs.order), ...apps.filter((a) => !seen.has(a.type))]
  const all = orderedRest.filter((a) => !pinnedSet.has(a.type))
  return { pinned, all }
}
