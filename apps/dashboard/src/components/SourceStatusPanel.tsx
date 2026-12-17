import { useEffect, useState } from 'react'
import { ChevronDown, LoaderCircle, RefreshCw } from 'lucide-react'
import { getAuthEpoch } from '../api/auth'
import { listSourceIndices, type ProjectSource } from '../api/integrations'
import { clsx } from '../lib/utils'
import { Button } from './ui'

export function SourceStatusPanel({ names, sources, loading, error, canRefresh, onRefresh, projectId }: {
  names: string[]
  sources: ProjectSource[]
  loading: boolean
  error: string | null
  canRefresh: boolean
  onRefresh: () => void
  projectId: string
}) {
  return <section className="space-y-2 rounded border border-border p-2">
    <div className="flex items-center justify-between gap-3">
      <h2 className="text-xs font-semibold uppercase tracking-wider text-fg-muted">Статус источников</h2>
      <Button size="icon" variant="ghost" title="Проверить" aria-label="Проверить источники" disabled={loading || !canRefresh || !names.length} onClick={onRefresh}>
        <RefreshCw className={clsx('h-3.5 w-3.5', loading && 'animate-spin')} />
      </Button>
    </div>
    <div className="space-y-2 rounded border border-border bg-surface-0 px-2 py-1.5">
    {!names.length && <p className="text-xs text-fg-dim">Нет настроенных источников</p>}
    {names.map((name) => {
      const source = sources.find((item) => item.code === name)
      const label = error ? 'статус не проверен'
        : !source ? 'не подключён'
        : source.status === 'offline' ? 'недоступен'
        : source.status === 'degraded' ? 'частично доступен' : 'онлайн'
      const statusClass = error || source?.status === 'degraded' ? 'text-medium'
        : source?.status === 'online' ? 'text-confirmed' : 'text-critical'
      return <div key={name}>
        <div className="flex items-center justify-between gap-3">
          <span className="text-xs text-fg">{source?.name ?? name}</span>
          {loading ? <LoaderCircle aria-label="Проверка источника" className="h-3.5 w-3.5 animate-spin text-fg-dim" />
            : <span className={clsx('shrink-0 text-[11px] font-medium', statusClass)}>{label}</span>}
        </div>
        {source && source.name !== name && <p className="text-[11px] text-fg-dim">{name}</p>}
        {!loading && !error && source?.capabilities?.includes('index_selection') && <AvailableIndices projectId={projectId} source={name} />}
        {!loading && !error && !source && <p className="text-[11px] text-critical">Проверьте имя источника, поля cookie в JSON и настройку backend в Gateway.</p>}
      </div>
    })}
    {error && <p role="alert" className="text-[11px] text-critical">{error}</p>}
    </div>
  </section>
}

function AvailableIndices({ projectId, source }: { projectId: string; source: string }) {
  const [open, setOpen] = useState(false)
  const [options, setOptions] = useState<string[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  useEffect(() => {
    if (!open) return
    const request = new AbortController()
    const epoch = getAuthEpoch()
    setLoading(true)
    setError(null)
    void listSourceIndices(projectId, source, request.signal).then((list) => {
      if (request.signal.aborted || epoch !== getAuthEpoch()) return
      setOptions(list.items.map((item) => item.name))
    }).catch((reason: unknown) => {
      if (!request.signal.aborted && epoch === getAuthEpoch()) {
        setOptions([])
        setError(reason instanceof Error ? reason.message : 'Не удалось получить список индексов')
      }
    }).finally(() => {
      if (!request.signal.aborted && epoch === getAuthEpoch()) setLoading(false)
    })
    return () => request.abort()
  }, [open, projectId, source])
  return <div className="mt-1">
    <button type="button" className="inline-flex items-center gap-1 text-[11px] text-fg-dim underline-offset-2 hover:underline" aria-expanded={open} onClick={() => setOpen((value) => !value)}>
      <ChevronDown className={clsx('h-3.5 w-3.5 shrink-0 transition-transform', open && 'rotate-180')} aria-hidden />
      {open ? 'Скрыть индексы' : `Доступные индексы${options.length ? ` (${options.length})` : ''}`}
    </button>
    {open && <div className="mt-1 max-h-48 overflow-y-auto rounded border border-border bg-surface-0 px-2 py-1">
      {loading && <p className="text-[11px] text-fg-dim">Загрузка индексов…</p>}
      {!loading && error && <p role="alert" className="text-[11px] text-critical">{error}</p>}
      {!loading && !error && options.length === 0 && <p className="text-[11px] text-fg-dim">Индексы не найдены</p>}
      {!loading && !error && options.map((name) => <p key={name} className="select-text font-mono text-[11px] text-fg">{name}</p>)}
    </div>}
  </div>
}
