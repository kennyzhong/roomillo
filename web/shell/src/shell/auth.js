// 会话客户端：boot 检查 / 登录 / 登出。
// 契约对应 internal/auth/auth.go 的三条端点；身份经 AppFrame props 下发子应用。

export async function whoami() {
  try {
    const res = await fetch('/api/session')
    if (res.status === 401) return null
    if (!res.ok) return null
    return (await res.json()).identity ?? null
  } catch {
    return null
  }
}

export async function login(user) {
  const res = await fetch('/api/session/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ user })
  })
  if (!res.ok) throw new Error(`登录失败（${res.status}）`)
  return (await res.json()).identity
}

export async function logout() {
  await fetch('/api/session/logout', { method: 'POST' })
}
