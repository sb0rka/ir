export type WorkspaceHistoryMode = 'push' | 'replace'

type ApplyTab = (tab: string) => void

let applyTab: ApplyTab = () => {}

function stripTrailingSlash(pathname: string): string {
  if (pathname.length > 1 && pathname.endsWith('/')) return pathname.slice(0, -1)
  return pathname
}

function investigationId(pathname: string): string | null {
  const prefix = '/investigations/'
  if (!pathname.startsWith(prefix)) return null
  const rest = pathname.slice(prefix.length)
  if (!rest || rest.includes('/')) return null
  try {
    const id = decodeURIComponent(rest)
    return id || null
  } catch {
    return null
  }
}

/** Tab id described by the pathname. Unknown paths are the queue. */
export function tabFromPathname(pathname: string): string {
  const path = stripTrailingSlash(pathname)
  if (path === '/' || path === '/queue') return 'queue'
  if (path === '/investigations') return 'investigations'
  return investigationId(path) ?? 'queue'
}

export function pathForTab(tab: string): string {
  if (tab === 'queue') return '/queue'
  if (tab === 'investigations') return '/investigations'
  return `/investigations/${encodeURIComponent(tab)}`
}

function browserLocation(): Location | null {
  if (typeof window === 'undefined') return null
  const location = window.location
  if (!location || typeof location.pathname !== 'string') return null
  return location
}

/** Tab named by the current address, or null when the app is not in a browser. */
export function currentLocationTab(): string | null {
  const location = browserLocation()
  if (!location) return null
  return tabFromPathname(location.pathname)
}

/** Make the current URL canonical and return the tab it names. Does not push history. */
export function adoptLocation(): string {
  const location = browserLocation()
  if (!location) return 'queue'
  const tab = tabFromPathname(location.pathname)
  const canonical = pathForTab(tab)
  if (location.pathname !== canonical && window.history?.replaceState) {
    window.history.replaceState(null, '', canonical + location.search + location.hash)
  }
  return tab
}

export function bindWorkspaceLocation(apply: ApplyTab): void {
  applyTab = apply
}

/** Read the address and publish it as the active tab. */
export function applyLocation(): void {
  if (!browserLocation()) return
  applyTab(adoptLocation())
}

/** Point the address at `tab`, then publish that tab. Same path does not add a history entry. */
export function showTab(tab: string, mode: WorkspaceHistoryMode = 'push'): void {
  const location = browserLocation()
  if (!location || !window.history?.pushState) {
    applyTab(tab)
    return
  }
  const canonical = pathForTab(tab)
  if (location.pathname !== canonical) {
    const next = canonical + location.search + location.hash
    if (mode === 'push') window.history.pushState(null, '', next)
    else window.history.replaceState(null, '', next)
  }
  applyLocation()
}
