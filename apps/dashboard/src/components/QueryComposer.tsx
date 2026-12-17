import { DndContext, PointerSensor, useSensor, useSensors } from '@dnd-kit/core'
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react'
import { Braces, Check, Eye, EyeOff, History, Loader2, Pencil, Play, Plus, Search } from 'lucide-react'
import {
  addFieldToPdql,
  defaultQuery,
  parseQueuePdql,
  pdqlToChips,
  serialize,
  serializeToggledChipSort,
  serializeWithoutChip,
  type ActiveSection,
  type ParseError,
  type ParseResult,
} from '../lib/pdql'
import {
  addEventQueryField,
  describeEventQuery,
  emptyEventQuery,
  eventQueryChips,
  eventQueryFingerprint,
  eventQueryFromLegacy,
  eventQueryLine,
  eventQueryHasEntityScope,
  fieldsForLanguage,
  readLimitClause,
  removeEventQueryChip,
  replacePdqlText,
  replaceWazuhPredicate,
  setEventQueryLimit,
  toggleEventQuerySort,
  type EventSourceMeta,
} from '../lib/eventQuery'
import {
  getConnectedSourceRevision,
  loadConnectedSourceCodes,
  loadConnectedSources,
  subscribeConnectedSources,
} from '../api/connectedSources'
import type { ProjectSource } from '../api/integrations'
import { loadEventFields } from '../api/eventFields'
import { filterFingerprint } from '../lib/queryFingerprint'
import {
  coerceQueueSource,
  visibleQueueSourceGroups,
  withoutFindingsUnavailableError,
} from '../lib/queueSources'
import { clsx } from '../lib/utils'
import { emptyContextQueue, useAppStore } from '../store/appStore'
import { usePdqlStore } from '../store/pdqlStore'
import {
  DEFAULT_QUEUE_SOURCE,
  QUEUE_SOURCE_OPTIONS,
  type AddedFilter,
  type EventQuery,
  type QueryHistoryEntry,
  type QueueSource,
} from '../types'
import { AlertSelectionActions } from './AlertSelectionActions'
import { EventQueryModal } from './pdql/EventQueryModal'
import { PdqlBuilderModal } from './pdql/PdqlBuilderModal'
import { FieldSearchList } from './pdql/FieldSearchList'
import {
  TimeIntervalButton,
  demoDayInterval,
  intervalButtonLabel,
  type TimeInterval,
} from './time-interval'
import { Button, Chip, SegmentedControl, Select } from './ui'

const DEMO_DAY_LABEL = '23.10.2025 весь день'
const SECTION_LABELS: { id: ActiveSection; label: string }[] = [
  { id: 'filter', label: 'Фильтр' },
  { id: 'columns', label: 'Поля' },
  { id: 'groups', label: 'Группы' },
]

function formatParseError(error: ParseError): string {
  return error.position > 0 ? `${error.message} (позиция ${error.position})` : error.message
}

function parseErrorText(result: ParseResult): string | null {
  if (result.ok === false) return formatParseError(result.error)
  return null
}

/** Caret index inside the empty quotes of a newly added `field = ""` filter. */
function emptyFilterValueCaret(pdql: string, field: string): number | null {
  const needle = `${field} = ""`
  const idx = pdql.lastIndexOf(needle)
  if (idx < 0) return null
  return idx + field.length + 4 // after ` = "`
}

function queueSourceLabel(source: QueueSource | undefined): string | undefined {
  return QUEUE_SOURCE_OPTIONS.find((option) => option.id === source)?.label
}

function QueueSourceToggle({
  value,
  connected,
  onChange,
}: {
  value: QueueSource
  connected: ReadonlySet<string> | null
  onChange: (value: QueueSource) => void
}) {
  const groups = visibleQueueSourceGroups(connected)
  return (
    <div className="flex flex-wrap items-center gap-2" role="group" aria-label="Тип сущности">
      {groups.map((group) => {
        const options = group.ids
          .map((id) => QUEUE_SOURCE_OPTIONS.find((option) => option.id === id))
          .filter((option): option is (typeof QUEUE_SOURCE_OPTIONS)[number] => option != null)

        return (
          <SegmentedControl
            key={group.category ?? group.ids.join('-')}
            label={group.category}
            value={value}
            options={options}
            onChange={onChange}
            aria-label={group.category ?? 'Тип сущности'}
          />
        )
      })}
    </div>
  )
}

const ADDED_FILTER_OPTIONS: Array<{
  id: AddedFilter
  title: string
  icon: 'eye-off' | 'none' | 'eye'
}> = [
  { id: 'hide_added', title: 'Скрыть добавленные', icon: 'eye-off' },
  { id: 'all', title: 'Показать все', icon: 'none' },
  { id: 'only_added', title: 'Скрыть не добавленные', icon: 'eye' },
]

/** 3-position slider in QueueSourceToggle chrome: hide added / all / only added. */
function AddedFilterToggle({
  value,
  onChange,
}: {
  value: AddedFilter
  onChange: (value: AddedFilter) => void
}) {
  const index = Math.max(
    0,
    ADDED_FILTER_OPTIONS.findIndex((option) => option.id === value),
  )
  const active = ADDED_FILTER_OPTIONS[index] ?? ADDED_FILTER_OPTIONS[1]

  const moveBy = (delta: number) => {
    const next = Math.min(
      ADDED_FILTER_OPTIONS.length - 1,
      Math.max(0, index + delta),
    )
    const option = ADDED_FILTER_OPTIONS[next]
    if (option) onChange(option.id)
  }

  return (
    <div
      role="slider"
      tabIndex={0}
      title={active.title}
      aria-label="Фильтр по добавленным в расследование"
      aria-valuemin={0}
      aria-valuemax={2}
      aria-valuenow={index}
      aria-valuetext={active.title}
      className="relative inline-flex min-h-9 w-36 overflow-hidden rounded border border-border bg-surface-0 outline-none focus-visible:ring-1 focus-visible:ring-fg/30"
      onKeyDown={(e) => {
        if (e.key === 'ArrowLeft' || e.key === 'ArrowDown') {
          e.preventDefault()
          moveBy(-1)
        } else if (e.key === 'ArrowRight' || e.key === 'ArrowUp') {
          e.preventDefault()
          moveBy(1)
        } else if (e.key === 'Home') {
          e.preventDefault()
          onChange('hide_added')
        } else if (e.key === 'End') {
          e.preventDefault()
          onChange('only_added')
        }
      }}
    >
      <span
        aria-hidden
        className="pointer-events-none absolute inset-y-0 w-1/3 bg-surface-3 transition-[left] duration-200 ease-out"
        style={{ left: `${(index * 100) / 3}%` }}
      />
      {ADDED_FILTER_OPTIONS.map((option) => (
        <button
          key={option.id}
          type="button"
          tabIndex={-1}
          title={option.title}
          aria-label={option.title}
          onClick={() => onChange(option.id)}
          className={clsx(
            'relative z-10 flex flex-1 items-center justify-center px-2.5 py-1.5 transition-colors',
            value === option.id ? 'text-fg' : 'text-fg-muted hover:text-fg',
          )}
        >
          {option.icon === 'eye-off' ? (
            <EyeOff className="h-3.5 w-3.5" />
          ) : option.icon === 'eye' ? (
            <Eye className="h-3.5 w-3.5" />
          ) : (
            <span className="block h-1 w-1 rounded-full bg-current opacity-60" />
          )}
        </button>
      ))}
    </div>
  )
}

function useProjectSources(): ProjectSource[] {
  const revision = useSyncExternalStore(
    subscribeConnectedSources,
    getConnectedSourceRevision,
    getConnectedSourceRevision,
  )
  const [sources, setSources] = useState<ProjectSource[]>([])
  useEffect(() => {
    let cancelled = false
    void loadConnectedSources()
      .then((next) => {
        if (!cancelled) setSources(next)
      })
      .catch(() => {
        if (!cancelled) setSources([])
      })
    return () => {
      cancelled = true
    }
  }, [revision])
  return sources
}

function SourceIndexPicker({
  sources,
  selected,
  onChange,
}: {
  sources: ProjectSource[]
  selected: Record<string, string>
  onChange: (sourceCode: string, indexName: string) => void
}) {
  const choices = sources.filter((source) => (source.configured_indices?.length ?? 0) > 0)
  if (choices.length === 0) return null
  return (
    <div className="flex flex-wrap items-center gap-2" role="group" aria-label="Индекс источника">
      {choices.map((source) => {
        const options = source.configured_indices ?? []
        const current = selected[source.code]
        const value = current && options.includes(current) ? current : options[0]
        return (
          <Select
            key={source.code}
            aria-label={`Индекс ${source.code}`}
            className="w-56"
            size="md"
            value={value}
            options={options.map((name) => ({ value: name, label: name }))}
            onChange={(indexName) => onChange(source.code, indexName)}
          />
        )
      })}
    </div>
  )
}

function useConnectedSources(): ReadonlySet<string> | null {
  const revision = useSyncExternalStore(
    subscribeConnectedSources,
    getConnectedSourceRevision,
    getConnectedSourceRevision,
  )
  const [codes, setCodes] = useState<ReadonlySet<string> | null>(null)
  useEffect(() => {
    let cancelled = false
    void loadConnectedSourceCodes()
      .then((next) => {
        if (!cancelled) setCodes(next)
      })
      .catch(() => {
        if (!cancelled) setCodes(null)
      })
    return () => {
      cancelled = true
    }
  }, [revision])
  return codes
}

/** Leave incidents, correlations, or attacks when their source is not connected. */
function useCoerceQueueSource(
  source: QueueSource,
  connected: ReadonlySet<string> | null,
  apply: (source: QueueSource) => void,
) {
  const applyRef = useRef(apply)
  applyRef.current = apply
  useEffect(() => {
    if (!connected) return
    const next = coerceQueueSource(source, connected)
    if (next === source) return
    applyRef.current(next)
    const error = useAppStore.getState().lastError
    const cleared = withoutFindingsUnavailableError(error)
    if (cleared !== error) useAppStore.setState({ lastError: cleared })
  }, [connected, source])
}

function useEventSources(enabled: boolean): EventSourceMeta[] {
  const [sources, setSources] = useState<EventSourceMeta[]>([])
  useEffect(() => {
    if (!enabled) return
    let cancelled = false
    void loadEventFields()
      .then((next) => {
        if (!cancelled) setSources(next)
      })
      .catch(() => {
        if (!cancelled) setSources([])
      })
    return () => {
      cancelled = true
    }
  }, [enabled])
  return sources
}

export function QueryComposer({
  pdql,
  timeInterval,
  executedFingerprint,
  history,
  extra,
  headerEnd,
  executing,
  queueSource,
  groupValues = [],
  onPdqlChange,
  onTimeChange,
  onQueueSourceChange,
  onExecute,
  onApplyHistory,
  eventQuery,
  eventSources,
  onEventQueryChange,
  connectedSources = null,
  projectSources = [],
  sourceIndices = {},
  onSourceIndexChange,
}: {
  pdql: string
  timeInterval: TimeInterval
  executedFingerprint: string | null
  history: QueryHistoryEntry[]
  extra?: React.ReactNode
  headerEnd?: React.ReactNode
  executing?: boolean
  queueSource?: QueueSource
  groupValues?: (string | null)[]
  onPdqlChange: (pdql: string) => void
  onTimeChange: (interval: TimeInterval) => void
  onQueueSourceChange?: (source: QueueSource) => void
  onExecute: () => void
  onApplyHistory: (entry: QueryHistoryEntry) => void
  eventQuery?: EventQuery
  eventSources?: EventSourceMeta[]
  onEventQueryChange?: (query: EventQuery) => void
  connectedSources?: ReadonlySet<string> | null
  projectSources?: ProjectSource[]
  sourceIndices?: Record<string, string>
  onSourceIndexChange?: (sourceCode: string, indexName: string) => void
}) {
  const loadFields = usePdqlStore((s) => s.loadFields)
  const fields = usePdqlStore((s) => s.fields)
  const fieldFreq = usePdqlStore((s) => s.fieldFreq)
  const fieldsError = usePdqlStore((s) => s.fieldsError)
  const [builderOpen, setBuilderOpen] = useState(false)
  const [historyOpen, setHistoryOpen] = useState(false)
  const [addOpen, setAddOpen] = useState(false)
  const [addSection, setAddSection] = useState<ActiveSection>('filter')
  const [addQuery, setAddQuery] = useState('')
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState(pdql)
  const [editError, setEditError] = useState<string | null>(null)
  const [focusCaret, setFocusCaret] = useState<number | null>(null)
  const draftInputRef = useRef<HTMLInputElement>(null)
  const draftKind = useRef<'pdql' | 'dql'>('pdql')
  const sensors = useSensors(useSensor(PointerSensor, { activationConstraint: { distance: 6 } }))

  useEffect(() => {
    void loadFields()
  }, [loadFields])

  useLayoutEffect(() => {
    if (!editing || focusCaret == null) return
    const el = draftInputRef.current
    if (!el) return
    const pos = focusCaret
    // Defer past input autoFocus so the caret stays between the empty quotes.
    const id = requestAnimationFrame(() => {
      el.focus()
      el.setSelectionRange(pos, pos)
    })
    return () => cancelAnimationFrame(id)
  }, [editing, draft, focusCaret])

  const eventsMode =
    eventQuery != null &&
    onEventQueryChange != null &&
    (queueSource === 'events' || (queueSource === 'entities' && eventQueryHasEntityScope(eventQuery)))
  const knownSources = eventSources ?? []
  const described = eventsMode ? describeEventQuery(eventQuery, knownSources, groupValues) : null
  const editDql =
    eventsMode &&
    described?.language !== 'pt_pdql' &&
    (described?.language === 'wazuh_dql' ||
      (knownSources.some((source) => source.languages.includes('wazuh_dql')) &&
        !knownSources.some((source) => source.languages.includes('pt_pdql'))))
  const parsed = parseQueuePdql(pdql)
  const chips = eventsMode ? eventQueryChips(eventQuery, knownSources) : parsed.ok ? pdqlToChips(parsed.ast) : []
  const filters = chips.filter((chip) => chip.kind === 'filter')
  const columns = chips.filter((chip) => chip.kind === 'column')
  const groups = chips.filter((chip) => chip.kind === 'group')
  const stale = eventsMode
    ? eventQueryFingerprint(eventQuery, timeInterval, groupValues, knownSources, sourceIndices) !== executedFingerprint
    : filterFingerprint(pdql, timeInterval, queueSource, groupValues, sourceIndices) !== executedFingerprint
  const parseError = eventsMode ? (described?.error ?? null) : parseErrorText(parsed)
  const preview = eventsMode ? eventQueryLine(eventQuery, knownSources, groupValues) : pdql
  const addFields = !eventsMode
    ? fields
    : described?.language === 'wazuh_dql' || editDql
      ? fieldsForLanguage(knownSources, 'wazuh_dql')
      : described?.language === 'pt_pdql'
        ? fieldsForLanguage(knownSources, 'pt_pdql')
        : [
            { name: 'host', type: 'string' as const, description: 'Хост' },
            { name: 'ip', type: 'ip' as const, description: 'IP-адрес' },
          ]

  useEffect(() => {
    if (!editing) setDraft(eventsMode ? preview : pdql)
  }, [editing, eventsMode, pdql, preview])

  const removeChip = (id: string) => {
    if (eventsMode) {
      onEventQueryChange(removeEventQueryChip(eventQuery, id, eventSources ?? []))
      return
    }
    if (!parsed.ok) return
    onPdqlChange(serializeWithoutChip(parsed.ast, id))
  }

  const toggleSortChip = (id: string) => {
    if (eventsMode) {
      onEventQueryChange(toggleEventQuerySort(eventQuery, id, eventSources ?? []))
      return
    }
    if (!parsed.ok) return
    onPdqlChange(serializeToggledChipSort(parsed.ast, id))
  }

  const addField = (name: string) => {
    if (eventsMode) {
      const base =
        editDql && eventQuery.appliedLanguage !== 'wazuh_dql' && name !== 'host' && name !== 'ip'
          ? { ...eventQuery, appliedLanguage: 'wazuh_dql' as const }
          : eventQuery
      const next = addEventQueryField(base, name, described?.language || editDql ? addSection : 'filter', addFields)
      onEventQueryChange(next)
      setAddOpen(false)
      setAddQuery('')
      const nextDescribed = describeEventQuery(next, knownSources)
      if (!nextDescribed.language) {
        setBuilderOpen(true)
        return
      }
      draftKind.current = nextDescribed.language === 'wazuh_dql' ? 'dql' : 'pdql'
      setDraft(eventQueryLine(next, knownSources))
      setEditError(null)
      setFocusCaret(null)
      setEditing(true)
      return
    }
    const next = addFieldToPdql(pdql, name, addSection, fields)
    onPdqlChange(next)
    setAddOpen(false)
    setAddQuery('')
    if (addSection !== 'filter') return
    const caret = emptyFilterValueCaret(next, name)
    setDraft(next)
    setEditError(null)
    setFocusCaret(caret)
    setEditing(true)
  }

  const exitEdit = () => {
    if (eventsMode) {
      if (draftKind.current === 'dql') {
        const read = readLimitClause(draft)
        if (read.error) {
          setEditError(read.error)
          return
        }
        if (!read.predicate) {
          const cleared = { ...eventQuery, wazuh: '', appliedLanguage: 'common' as const }
          onEventQueryChange(read.limit != null ? setEventQueryLimit(cleared, read.limit) : cleared)
          setEditError(null)
          setFocusCaret(null)
          setEditing(false)
          return
        }
        const result = replaceWazuhPredicate(eventQuery, read.predicate)
        if (result.error) {
          setEditError(result.error)
          return
        }
        onEventQueryChange(read.limit != null ? setEventQueryLimit(result.query, read.limit) : result.query)
        setEditError(null)
        setFocusCaret(null)
        setEditing(false)
        return
      }
      const result = replacePdqlText(eventQuery, draft)
      if (result.error) {
        setEditError(result.error)
        return
      }
      onEventQueryChange(result.query)
      setEditError(null)
      setFocusCaret(null)
      setEditing(false)
      return
    }
    const result = parseQueuePdql(draft)
    if (result.ok === false) {
      setEditError(formatParseError(result.error))
      return
    }
    onPdqlChange(serialize(result.ast))
    setEditError(null)
    setFocusCaret(null)
    setEditing(false)
  }

  return (
    <div className="border-b border-border bg-surface-1 px-4 py-3">
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <TimeIntervalButton
          value={timeInterval}
          onChange={onTimeChange}
          onExecute={(interval) => {
            onTimeChange(interval)
            onExecute()
          }}
        />
        {queueSource && onQueueSourceChange && (
          <QueueSourceToggle
            value={queueSource}
            connected={connectedSources}
            onChange={onQueueSourceChange}
          />
        )}
        {(queueSource === 'events' || queueSource === 'entities') && onSourceIndexChange && (
          <SourceIndexPicker sources={projectSources} selected={sourceIndices} onChange={onSourceIndexChange} />
        )}
        {headerEnd}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {filters.map((chip) => (
          <Chip
            key={chip.id}
            onRemove={() => removeChip(chip.id)}
          >
            {chip.label}
          </Chip>
        ))}
        {columns.map((chip) => (
          <Chip
            key={chip.id}
            title={chip.sort ? 'Сменить направление сортировки' : undefined}
            onClick={chip.sort ? () => toggleSortChip(chip.id) : undefined}
            onRemove={() => removeChip(chip.id)}
          >
            <span className="text-fg-dim">select</span> {chip.label}
          </Chip>
        ))}
        {groups.map((chip) => (
          <Chip key={chip.id} onRemove={() => removeChip(chip.id)}>
            {chip.label}
          </Chip>
        ))}
        <div className="relative">
          <Button
            size="sm"
            variant="ghost"
            title="Добавить поле"
            onClick={() => setAddOpen((open) => !open)}
          >
            <Plus className="h-3.5 w-3.5" />
          </Button>
          {addOpen && (
            <>
              <div className="fixed inset-0 z-20" onClick={() => setAddOpen(false)} />
              <div className="absolute left-0 top-full z-30 mt-1 w-80 overflow-hidden rounded border border-border bg-surface-2 shadow-xl">
                {(!eventsMode || described?.language || editDql) && (
                <div className="grid grid-cols-3 gap-1 border-b border-border p-1">
                  {SECTION_LABELS.map((section) => (
                    <button
                      key={section.id}
                      type="button"
                      onClick={() => setAddSection(section.id)}
                      className={clsx(
                        'rounded px-1.5 py-1 text-[11px]',
                        addSection === section.id
                          ? 'bg-surface-3 text-fg'
                          : 'text-fg-muted hover:text-fg',
                      )}
                    >
                      {section.label}
                    </button>
                  ))}
                </div>
                )}
                <label className="flex items-center gap-1.5 border-b border-border px-2 py-1.5">
                  <Search className="h-3.5 w-3.5 text-fg-dim" />
                  <input
                    autoFocus
                    value={addQuery}
                    onChange={(e) => setAddQuery(e.target.value)}
                    placeholder="Найти поле"
                    className="w-full bg-transparent text-xs text-fg outline-none placeholder:text-fg-dim"
                  />
                </label>
                <div className="max-h-72 overflow-auto">
                  {fieldsError && (
                    <div className="px-3 py-2 text-[11px] text-critical">{fieldsError}</div>
                  )}
                  <DndContext sensors={sensors}>
                    <FieldSearchList
                      idPrefix="composer"
                      fields={addFields}
                      freq={fieldFreq}
                      query={addQuery}
                      onChoose={addField}
                      onActivate={addField}
                    />
                  </DndContext>
                </div>
              </div>
            </>
          )}
        </div>
        <div className="relative">
          <Button
            size="sm"
            variant="ghost"
            title="История"
            onClick={() => setHistoryOpen((open) => !open)}
          >
            <History className="h-3.5 w-3.5" />
          </Button>
          {historyOpen && (
            <>
              <div className="fixed inset-0 z-20" onClick={() => setHistoryOpen(false)} />
              <div className="absolute left-0 top-full z-30 mt-1 w-80 max-w-[calc(100vw-2rem)] overflow-hidden rounded border border-border bg-surface-2 shadow-xl">
                <button
                  type="button"
                  className="flex w-full flex-col items-start gap-0.5 px-3 py-2 text-left hover:bg-surface-3"
                  onClick={() => {
                    onTimeChange(demoDayInterval())
                    setHistoryOpen(false)
                  }}
                >
                  <span className="text-xs text-fg">{DEMO_DAY_LABEL}</span>
                  <span className="font-mono text-[11px] text-fg-dim">пресет времени</span>
                </button>
                {history.length > 0 && (
                  <div className="border-t border-border px-3 py-1 text-[10px] uppercase tracking-wider text-fg-dim">
                    Недавние
                  </div>
                )}
                {history.map((entry) => (
                  <button
                    key={filterFingerprint(
                      entry.pdql,
                      entry.timeInterval,
                      entry.queueSource,
                      entry.groupValues,
                      entry.sourceIndices,
                    )}
                    type="button"
                    className="flex w-full flex-col items-start gap-0.5 px-3 py-2 text-left hover:bg-surface-3"
                    onClick={() => {
                      onApplyHistory(entry)
                      setHistoryOpen(false)
                    }}
                  >
                    <span className="w-full truncate font-mono text-[11px] text-fg">
                      {entry.pdql || '—'}
                    </span>
                    <span className="font-mono text-[11px] text-fg-dim">
                      {intervalButtonLabel(entry.timeInterval)}
                      {queueSourceLabel(entry.queueSource)
                        ? ` · ${queueSourceLabel(entry.queueSource)}`
                        : ''}
                    </span>
                  </button>
                ))}
              </div>
            </>
          )}
        </div>
        {extra}
      </div>
      <div className="mt-2 flex items-center gap-2">
        {editing ? (
          <input
            ref={draftInputRef}
            autoFocus
            value={draft}
            spellCheck={false}
            onChange={(e) => {
              setDraft(e.target.value)
              setEditError(null)
              setFocusCaret(null)
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter') exitEdit()
              if (e.key === 'Escape') {
                setDraft(preview)
                setEditError(null)
                setFocusCaret(null)
                setEditing(false)
              }
            }}
            className="min-w-0 flex-1 rounded border border-border bg-surface-0 px-2 py-1.5 font-mono text-xs text-fg outline-none focus:border-fg/40"
          />
        ) : (
          <div
            className="min-w-0 flex-1 truncate rounded border border-transparent px-2 py-1.5 font-mono text-xs text-fg-muted"
            title={preview}
          >
            {eventsMode ? preview : preview || serialize(defaultQuery())}
          </div>
        )}
        <Button
          size="sm"
          variant="ghost"
          title={
            editing
              ? 'Выйти из редактирования'
              : editDql
                ? 'Редактировать DQL'
                : 'Редактировать PDQL'
          }
          onClick={() => {
            if (editing) {
              exitEdit()
              return
            }
            draftKind.current = editDql ? 'dql' : 'pdql'
            setDraft(preview)
            setEditError(null)
            setFocusCaret(null)
            setEditing(true)
          }}
        >
          {editing ? <Check className="h-3.5 w-3.5" /> : <Pencil className="h-3.5 w-3.5" />}
        </Button>
        <Button
          size="sm"
          variant="default"
          title={eventsMode ? 'Конструктор запроса' : 'Конструктор PDQL'}
          onClick={() => setBuilderOpen(true)}
        >
          <Braces className="h-3.5 w-3.5" />
          Конструктор
        </Button>
        <Button
          size="sm"
          variant={stale ? 'primary' : 'default'}
          disabled={executing}
          title={stale ? 'Показываемый результат не соответствует фильтру' : 'Выполнить поиск'}
          onClick={onExecute}
        >
          {executing ? (
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <Play className="h-3.5 w-3.5" />
          )}
          {stale ? 'Выполнить · фильтр изменен' : 'Выполнить'}
        </Button>
      </div>
      {(editError || parseError) && (
        <div className="mt-1 text-[11px] text-critical">{editError ?? parseError}</div>
      )}

      {eventsMode ? (
        <EventQueryModal
          open={builderOpen}
          query={eventQuery}
          sources={eventSources ?? []}
          timeInterval={timeInterval}
          onClose={() => setBuilderOpen(false)}
          onApply={(next) => {
            onEventQueryChange(next)
            setBuilderOpen(false)
          }}
          onExecute={(next) => {
            onEventQueryChange(next)
            setBuilderOpen(false)
            onExecute()
          }}
        />
      ) : (
      <PdqlBuilderModal
        open={builderOpen}
        initialPdql={pdql}
        timeInterval={timeInterval}
        onClose={() => setBuilderOpen(false)}
        onApply={(text) => {
          onPdqlChange(text)
          setBuilderOpen(false)
        }}
        onExecute={(text) => {
          onPdqlChange(text)
          setBuilderOpen(false)
          onExecute()
        }}
      />
      )}
    </div>
  )
}

export function GlobalQueryComposer() {
  const pdql = useAppStore((s) => s.queuePdql)
  const timeInterval = useAppStore((s) => s.timeInterval)
  const queueSource = useAppStore((s) => s.queueSource)
  const groupValues = useAppStore((s) => s.groupValues)
  const executedFingerprint = useAppStore((s) => s.executedFingerprint)
  const history = useAppStore((s) => s.queryHistory)
  const executing = useAppStore((s) => s.queueLoading)
  const setQueuePdql = useAppStore((s) => s.setQueuePdql)
  const setTimeInterval = useAppStore((s) => s.setTimeInterval)
  const setQueueSource = useAppStore((s) => s.setQueueSource)
  const applyQueueHistory = useAppStore((s) => s.applyQueueHistory)
  const loadQueue = useAppStore((s) => s.loadQueue)
  const eventQuery = useAppStore((s) => s.eventQuery)
  const setEventQuery = useAppStore((s) => s.setEventQuery)
  const eventSources = useEventSources(
    queueSource === 'events' || (queueSource === 'entities' && eventQueryHasEntityScope(eventQuery)),
  )
  const connectedSources = useConnectedSources()
  const projectSources = useProjectSources()
  const sourceIndices = useAppStore((s) => s.sourceIndices)
  const setQueueSourceIndex = useAppStore((s) => s.setQueueSourceIndex)
  useCoerceQueueSource(queueSource, connectedSources, setQueueSource)
  useEffect(() => {
    for (const source of projectSources) {
      const allowed = source.configured_indices ?? []
      if (allowed.length === 0 || allowed.includes(sourceIndices[source.code] ?? '')) continue
      setQueueSourceIndex(source.code, allowed[0]!)
    }
  }, [projectSources, sourceIndices, setQueueSourceIndex])

  return (
    <QueryComposer
      pdql={pdql}
      timeInterval={timeInterval}
      queueSource={queueSource}
      groupValues={groupValues}
      executedFingerprint={executedFingerprint}
      history={history}
      executing={executing}
      headerEnd={<AlertSelectionActions />}
      onPdqlChange={setQueuePdql}
      onTimeChange={setTimeInterval}
      onQueueSourceChange={setQueueSource}
      onApplyHistory={applyQueueHistory}
      onExecute={() => void loadQueue()}
      eventQuery={eventQuery}
      eventSources={eventSources}
      onEventQueryChange={setEventQuery}
      connectedSources={connectedSources}
      projectSources={projectSources}
      sourceIndices={sourceIndices}
      onSourceIndexChange={setQueueSourceIndex}
    />
  )
}

export function ContextQueryComposer({
  investigationId,
  extra,
}: {
  investigationId: string
  extra?: React.ReactNode
}) {
  const queue = useAppStore((s) => s.contextQueue[investigationId]) ?? emptyContextQueue
  const setContextQueue = useAppStore((s) => s.setContextQueue)
  const executeContextQuery = useAppStore((s) => s.executeContextQuery)
  const eventQuery = queue.eventQuery ?? emptyEventQuery()
  const eventSources = useEventSources(
    queue.queueSource === 'events' ||
      (queue.queueSource === 'entities' && eventQueryHasEntityScope(eventQuery)),
  )
  const connectedSources = useConnectedSources()
  const projectSources = useProjectSources()
  useCoerceQueueSource(queue.queueSource, connectedSources, (queueSource) => {
    setContextQueue(investigationId, { queueSource, sourceErrors: [] })
  })
  useEffect(() => {
    let next = queue.sourceIndices
    let changed = false
    for (const source of projectSources) {
      const allowed = source.configured_indices ?? []
      if (allowed.length === 0 || allowed.includes(next[source.code] ?? '')) continue
      next = { ...next, [source.code]: allowed[0]! }
      changed = true
    }
    if (changed) setContextQueue(investigationId, { sourceIndices: next })
  }, [projectSources, queue.sourceIndices, investigationId, setContextQueue])

  return (
    <QueryComposer
      pdql={queue.pdql}
      timeInterval={queue.timeInterval}
      queueSource={queue.queueSource}
      groupValues={queue.groupValues}
      executedFingerprint={queue.executedFingerprint}
      history={queue.queryHistory}
      executing={queue.loading}
      extra={extra}
      eventQuery={eventQuery}
      eventSources={eventSources}
      onEventQueryChange={(next) => setContextQueue(investigationId, { eventQuery: next })}
      projectSources={projectSources}
      sourceIndices={queue.sourceIndices}
      onSourceIndexChange={(sourceCode, indexName) => {
        if (queue.sourceIndices[sourceCode] === indexName) return
        setContextQueue(investigationId, { sourceIndices: { ...queue.sourceIndices, [sourceCode]: indexName } })
      }}
      headerEnd={
        <>
          <AddedFilterToggle
            value={queue.addedFilter}
            onChange={(addedFilter) => setContextQueue(investigationId, { addedFilter })}
          />
          <AlertSelectionActions investigationId={investigationId} />
        </>
      }
      onPdqlChange={(pdql) => setContextQueue(investigationId, { pdql })}
      onTimeChange={(timeInterval) => setContextQueue(investigationId, { timeInterval })}
      onQueueSourceChange={(queueSource) => setContextQueue(investigationId, { queueSource })}
      onApplyHistory={(entry) =>
        setContextQueue(investigationId, {
          pdql: entry.pdql,
          timeInterval: entry.timeInterval,
          queueSource: entry.queueSource ?? DEFAULT_QUEUE_SOURCE,
          groupValues: entry.groupValues ?? [],
          eventQuery:
            entry.eventQuery ??
            ((entry.queueSource ?? queue.queueSource) === 'events'
              ? eventQueryFromLegacy(entry.pdql)
              : queue.eventQuery),
        })
      }
      onExecute={() => {
        void executeContextQuery(investigationId)
      }}
      connectedSources={connectedSources}
    />
  )
}
