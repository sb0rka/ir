import { useEffect, useState } from 'react'
import { LoaderCircle, RefreshCw } from 'lucide-react'
import { getAuthEpoch } from '../api/auth'
import { listSourceIndices, type ProjectSource } from '../api/integrations'
import { setSourceField, parseConfiguration } from '../lib/configuration'
import { clsx } from '../lib/utils'
import { Button } from './ui'

export function SourceStatusPanel({ names, sources, loading, error, canRefresh, onRefresh, projectId, configuration, canEdit, onConfiguration }: {
  names: string[]
  sources: ProjectSource[]
  loading: boolean
  error: string | null
  canRefresh: boolean
  onRefresh: () => void
  projectId: string
  configuration: string
  canEdit: boolean
  onConfiguration: (value: string) => void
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
        {!loading && !error && source?.capabilities?.includes('index_selection') && <SourceIndexControl projectId={projectId} source={name} configuration={configuration} disabled={!canEdit} onConfiguration={onConfiguration} />}
        {!loading && !error && !source && <p className="text-[11px] text-critical">Проверьте имя источника, поля cookie в JSON и настройку backend в Gateway.</p>}
      </div>
    })}
    {error && <p role="alert" className="text-[11px] text-critical">{error}</p>}
    </div>
  </section>
}

function sourceField(text: string, source: string, key: string): string {
  try { return parseConfiguration(text)[source]?.[key] ?? '' }
  catch { return '' }
}

function SourceIndexControl({ projectId, source, configuration, disabled, onConfiguration }: {
  projectId: string
  source: string
  configuration: string
  disabled: boolean
  onConfiguration: (value: string) => void
}) {
  const [options, setOptions] = useState<string[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const draft = sourceField(configuration, source, 'index')
  useEffect(() => {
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
  }, [projectId, source])
  const apply = (value: string) => {
    try {
      onConfiguration(setSourceField(configuration, source, 'index', value))
      setError(null)
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : 'Некорректный JSON')
    }
  }
  const choices = draft !== '' && !options.includes(draft) ? [draft, ...options] : options
  return <div className="mt-1 space-y-1">
    <label className="text-[11px] text-fg-dim" htmlFor={`source-index-${source}`}>Индекс</label>
    {choices.length > 0 && <select id={`source-index-${source}`} aria-label={`Индекс ${source}`} className="block w-full rounded border border-border bg-surface-0 px-2 py-1 text-xs text-fg outline-none focus:border-fg/40" value={draft} disabled={disabled} onChange={(event) => apply(event.target.value)}>
      <option value="">по умолчанию</option>
      {choices.map((name) => <option key={name} value={name}>{name}</option>)}
    </select>}
    <input aria-label={`Шаблон индекса ${source}`} value={draft} placeholder="шаблон или точное имя" disabled={disabled} spellCheck={false} autoComplete="off" onChange={(event) => apply(event.target.value)} className="block w-full rounded border border-border bg-surface-0 px-2 py-1 font-mono text-xs text-fg outline-none focus:border-fg/40" />
    {loading && <p className="text-[11px] text-fg-dim">Загрузка индексов…</p>}
    {!loading && options.length === 0 && !error && <p className="text-[11px] text-fg-dim">Список недоступен. Имя или шаблон можно ввести вручную.</p>}
    {error && <p role="alert" className="text-[11px] text-critical">{error}</p>}
  </div>
}
