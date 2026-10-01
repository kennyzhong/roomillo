// 应用注册表：来自后端 /api/apps（= spi 配方表，"import 即注册"的插件自动出现）。
export async function fetchApps() {
  try {
    const res = await fetch('/api/apps')
    if (!res.ok) return []
    return await res.json()
  } catch {
    return []
  }
}
