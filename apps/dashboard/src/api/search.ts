import {
  DEFAULT_QUEUE_SOURCE,
  type AlertEvent,
  type ContextEvent,
  type CorrelationGroup,
  type Entity,
  type EventGroupItem,
  type FilterChip,
  type QueueItem,
  type QueueSource,
} from '../types'
import { getProjectId, resolveTimeRange } from './env'
import { gatewayClient } from './clients'
import { unwrapError } from './error'
import { mapEntityKind, mapGatewayEntity, mapGatewayEvent, mapGatewayFinding } from './adapters'
import {
  findingResolveCache,
  findingResolveCacheKey,
  isFindingResolveSoftFail,
  type FindingResolveResult,
} from './findingResolveCache'
import { pickFindingAccounts, pickFindingChildEvents, pickFindingHosts, type FindingResolveKey } from '../lib/correlationSubevents'
import { ruleLevelBucketClause } from '../lib/ruleLevel'
import { matchesChips } from '../lib/filters'
import {
  alertMatchesPdql,
  astToEventAggregate,
  astToEventSearch,
  astToFilterChips,
  DEFAULT_QUEUE_LIMIT,
  effectiveQueueLimit,
  findingUuidFromAst,
  isSiemSource,
  pdqlToSearchParts,
  timeIntervalFromAst,
  type QueryAst,
  type PdqlSearchEntity,
} from '../lib/pdql'
import { loadEventFields } from './eventFields'
import { sortQueueAlerts, type QueueSort } from '../lib/queueSort'
import {
  describeEventQuery,
  eventQueryHasEntityScope,
  eventTimeInterval,
  type EventQuery,
  type EventSourceMeta,
} from '../lib/eventQuery'
import { inResolvedInterval, resolve, type TimeInterval } from '../components/time-interval/model'
import type { components as Gw } from '@ir/contract/gateway'

type FindingsBody = Gw['schemas']['SearchFindingsRequest']
type FindingKind = Gw['schemas']['FindingKind']
type EventsBody = Gw['schemas']['SearchEventsRequest']
type AggregateBody = Gw['schemas']['AggregateEventsRequest']

function withSourceIndices<T extends EventsBody | AggregateBody>(
  body: T,
  sourceIndices?: Record<string, string>,
): T {
  if (!sourceIndices || Object.keys(sourceIndices).length === 0) return body
  return { ...body, source_indices: sourceIndices }
}
type Capability = Gw['schemas']['Capability']

/** Gateway search endpoints accept at most 100 records per request. */
const GATEWAY_PAGE_MAX = 100
const NAD_SOURCE = 'pt-nad'

/**
 * Split the PDQL limit(N) into Gateway pages. Sources without a continuation
 * cursor (MaxPatrol events/correlations) stop after the first page, so the
 * loaded count can stay below N — the header shows loaded / total honestly.
 */
function pagePlan(limit: number): { pageLimit: number; maxPages: number } {
  const pageLimit = Math.min(limit, GATEWAY_PAGE_MAX)
  return { pageLimit, maxPages: Math.max(1, Math.ceil(limit / pageLimit)) }
}

function projectHeader() {
  const projectId = getProjectId()
  if (!projectId) throw new Error('Проект не выбран')
  return { header: { 'X-Project-ID': projectId } } as const
}

export interface QueueSearchResult {
  alerts: Record<string, AlertEvent>
  correlations: Record<string, CorrelationGroup>
  queueOrder: QueueItem[]
  entities: Record<string, Entity>
  contextEvents: Record<string, ContextEvent>
  eventGroups: EventGroupItem[]
  sourceErrors: string[]
  availableSources: string[]
  /** @deprecated Mock sources removed from Gateway; always empty. */
  mockSources: string[]
  /** Wide range ∩ PDQL time — when set, UI time button should adopt this range. */
  effectiveTimeInterval?: TimeInterval
  /** Vendor match count when Gateway reported total; omitted when unknown. */
  total?: number
}

function emptyQueue(sourceErrors: string[], availableSources: string[]): QueueSearchResult {
  return {
    alerts: {},
    correlations: {},
    queueOrder: [],
    entities: {},
    contextEvents: {},
    eventGroups: [],
    sourceErrors,
    availableSources,
    mockSources: [],
  }
}

/** Prefer response.total; otherwise sum source_states totals when every non-failed source reported one. */
function gatewaySearchTotal(data: {
  total?: number
  source_states?: { status: string; total?: number }[]
}): number | undefined {
  if (typeof data.total === 'number' && Number.isFinite(data.total)) return data.total
  const states = data.source_states ?? []
  const ok = states.filter((state) => state.status !== 'failed')
  if (!ok.length || ok.some((state) => typeof state.total !== 'number')) return undefined
  return ok.reduce((sum, state) => sum + (state.total as number), 0)
}

function buildFindingsBody(
  chips: FilterChip[],
  timeInterval: TimeInterval,
  kinds: FindingKind[],
  limit: number = DEFAULT_QUEUE_LIMIT,
): FindingsBody {
  const body: FindingsBody = {
    time_range: resolve(timeInterval),
    limit: pagePlan(limit).pageLimit,
    kinds,
  }
  const sources = chips.find((c) => c.field === 'source')?.values
  if (sources?.length) body.sources = sources
  return body
}

function matchesQuery(alert: AlertEvent, query?: string): boolean {
  if (!query?.trim()) return true
  const needle = query.trim().toLowerCase()
  const haystack = [
    alert.title,
    alert.rule,
    alert.description,
    ...Object.values(alert.raw ?? {}),
  ]
    .filter(Boolean)
    .join(' ')
    .toLowerCase()
  return haystack.includes(needle)
}

async function capableSources(capability: Capability): Promise<{ defaults: string[]; available: string[] }> {
  const { data, error, response } = await gatewayClient.GET('/api/v1/sources', {
    params: projectHeader(),
  })
  if (error || !data) throw unwrapError(error, response.status)
  const capable = (data.items ?? []).filter((item) => item.capabilities?.includes(capability))
  const online = capable.filter((item) => item.status === 'online')
  return {
    defaults: online.map((item) => item.code),
    available: capable.map((item) => item.code),
  }
}

function resolveAllowedSources(
  chips: FilterChip[],
  sources: { defaults: string[]; available: string[] },
): string[] {
  const selectedSources = chips.find((c) => c.field === 'source')?.values
  if (selectedSources?.length) return selectedSources
  return sources.defaults.length ? sources.defaults : sources.available
}

function finishQueue(
  alertList: AlertEvent[],
  entities: Record<string, Entity>,
  chips: FilterChip[],
  query: string | undefined,
  sourceErrors: string[],
  availableSources: string[],
  sort?: QueueSort,
  eventGroups: EventGroupItem[] = [],
  total?: number,
): QueueSearchResult {
  const filtered = sortQueueAlerts(
    alertList
      .filter((alert) => matchesQuery(alert, query))
      .filter((alert) =>
        matchesChips(alert.entityIds, alert.severity, alert.source, alert.status, chips, entities),
      ),
    sort,
  )

  const queueAlerts: Record<string, AlertEvent> = {}
  const queueOrder: QueueItem[] = []
  for (const alert of filtered) {
    queueAlerts[alert.id] = alert
    queueOrder.push({ kind: 'alert', id: alert.id })
  }
  return {
    alerts: queueAlerts,
    correlations: {},
    queueOrder,
    entities,
    contextEvents: {},
    sourceErrors: [...new Set(sourceErrors)],
    availableSources,
    mockSources: [],
    eventGroups,
    ...(typeof total === 'number' ? { total } : {}),
  }
}

async function searchFindingKind(
  body: FindingsBody,
  limit: number = DEFAULT_QUEUE_LIMIT,
): Promise<{
  findings: Gw['schemas']['Finding'][]
  sourceErrors: string[]
  total?: number
}> {
  const findings: Gw['schemas']['Finding'][] = []
  const sourceErrors: string[] = []
  let total: number | undefined
  let cursor: string | undefined
  const { maxPages } = pagePlan(limit)
  for (let page = 0; page < maxPages && findings.length < limit; page++) {
    const pageLimit = Math.min(GATEWAY_PAGE_MAX, limit - findings.length)
    const { data, error, response } = await gatewayClient.POST('/api/v1/findings/search', {
      params: projectHeader(),
      body: { ...body, limit: pageLimit, cursor },
    })
    if (error || !data) throw unwrapError(error, response.status)
    findings.push(...(data.findings ?? []))
    if (total === undefined) total = gatewaySearchTotal(data)
    for (const err of data.source_errors ?? []) {
      sourceErrors.push(`${err.source}: ${err.message}`)
    }
    if (!data.next_cursor) break
    cursor = data.next_cursor
  }
  if (findings.length > limit) findings.length = limit
  return { findings, sourceErrors, ...(typeof total === 'number' ? { total } : {}) }
}

async function searchFindingsQueue(
  chips: FilterChip[],
  timeInterval: TimeInterval,
  query: string | undefined,
  kind: FindingKind,
  sort?: QueueSort,
  limit: number = DEFAULT_QUEUE_LIMIT,
): Promise<QueueSearchResult> {
  const sources = await capableSources('findings')
  const sourceErrors: string[] = []
  const allowedSources = resolveAllowedSources(chips, sources)

  if (!allowedSources.length) {
    return emptyQueue(['Нет доступных online-источников findings'], sources.available)
  }

  const merged = new Map<string, Gw['schemas']['Finding']>()
  const body = buildFindingsBody(chips, timeInterval, [kind], limit)
  body.sources = allowedSources
  const page = await searchFindingKind(body, limit)
  sourceErrors.push(...page.sourceErrors)
  for (const finding of page.findings) {
    const id = `${finding.ref.source_code}/${finding.ref.record_type}/${finding.ref.external_id}`
    merged.set(id, finding)
  }

  const entities: Record<string, Entity> = {}
  const alertList: AlertEvent[] = []
  for (const finding of merged.values()) {
    const mapped = mapGatewayFinding(finding)
    for (const entity of mapped.entities) entities[entity.id] = entity
    alertList.push(mapped.alert)
  }
  return finishQueue(alertList, entities, chips, query, sourceErrors, sources.available, sort, [], page.total)
}

function sourcesForEventSearch(allowed: string[], hasControls: boolean): string[] {
  if (!hasControls) return allowed
  return allowed.filter((code) => code !== NAD_SOURCE)
}

function mergeEventGroups(groups: Gw['schemas']['EventGroup'][]): EventGroupItem[] {
  const merged = new Map<string, EventGroupItem>()
  for (const group of groups) {
    const values = group.values ?? []
    const key = `${group.source_code}\n${JSON.stringify(values)}`
    const prev = merged.get(key)
    if (prev) {
      prev.count += group.count
      continue
    }
    merged.set(key, {
      source_code: group.source_code,
      values,
      count: group.count,
    })
  }
  return [...merged.values()].sort((a, b) => b.count - a.count)
}

async function aggregateEventsQueue(
  ast: QueryAst,
  timeInterval: TimeInterval,
  allowedSources: string[],
  sourceIndices?: Record<string, string>,
): Promise<{ groups: EventGroupItem[]; sourceErrors: string[] }> {
  const parts = astToEventAggregate(ast)
  if (!parts) return { groups: [], sourceErrors: [] }
  const body: AggregateBody = withSourceIndices({
    time_range: resolve(timeInterval),
    // SIEM PDQL semantics: after group(), limit(N) bounds the number of groups.
    limit: effectiveQueueLimit(ast),
    sources: allowedSources,
    group_by: parts.group_by,
  }, sourceIndices)
  if (parts.filter) body.filter = parts.filter
  if (parts.sort) body.sort = parts.sort
  const { data, error, response } = await gatewayClient.POST('/api/v1/events/aggregate', {
    params: projectHeader(),
    body,
  })
  if (error || !data) throw unwrapError(error, response.status)
  return {
    groups: mergeEventGroups(data.groups ?? []),
    sourceErrors: (data.source_errors ?? []).map((err) => `${err.source}: ${err.message}`),
  }
}

function findingUuidResolveKeys(
  uuid: string,
  timeRange: { from: string; to: string },
  sources: string[],
  recordType: FindingResolveKey['record_type'],
): FindingResolveKey[] {
  return sources
    .filter((source_code) => isSiemSource(source_code))
    .map((source_code) => ({
      source_code,
      record_type: recordType,
      external_id: uuid,
      time_range: timeRange,
    }))
}

function findingRefBody(key: FindingResolveKey): Gw['schemas']['SourceObjectRef'] {
  return {
    source_code: key.source_code,
    ...(key.source_instance ? { source_instance: key.source_instance } : {}),
    record_type: key.record_type,
    external_id: key.external_id,
    time_range: key.time_range,
  }
}

function entitiesFromGateway(events: Gw['schemas']['Event'][], extra: Gw['schemas']['Entity'][]) {
  const entities: Record<string, Entity> = {}
  for (const entity of extra) {
    const mapped = mapGatewayEntity(entity)
    entities[mapped.id] = mapped
  }
  const alertList: AlertEvent[] = []
  const seen = new Set<string>()
  for (const event of events) {
    const entityIds: string[] = []
    for (const mention of event.entities ?? []) {
      if (!mention.type || !mention.value) continue
      const mapped = mapGatewayEntity({
        type: mention.type,
        value: mention.value,
        attributes: {},
        sources: event.source_code
          ? [
              {
                source_code: event.source_code,
                source_entity_id: `${mention.type}:${mention.value}`,
                fetched_at: event.fetched_at,
              },
            ]
          : [],
      })
      const prev = entities[mapped.id]
      entities[mapped.id] = prev
        ? { ...prev, source: prev.source ?? mapped.source }
        : mapped
      entityIds.push(mapped.id)
    }
    const alert = mapGatewayEvent(event, entityIds)
    if (seen.has(alert.id)) continue
    seen.add(alert.id)
    alertList.push(alert)
  }
  return { alertList, entities }
}

function entitiesFromResolvedEvents(events: AlertEvent[]): Record<string, Entity> {
  const entities: Record<string, Entity> = {}
  for (const event of events) {
    for (const id of event.entityIds) {
      if (entities[id]) continue
      const sep = id.indexOf(':')
      if (sep <= 0) continue
      entities[id] = {
        id,
        kind: mapEntityKind(id.slice(0, sep)),
        label: id.slice(sep + 1),
        attributes: {},
        source: event.source,
      }
    }
  }
  return entities
}

async function resolveUuidFindingQueue(
  ast: QueryAst,
  uuid: string,
  recordType: FindingResolveKey['record_type'],
  timeInterval: TimeInterval,
  allowedSources: string[],
  availableSources: string[],
): Promise<QueueSearchResult | null> {
  const time_range = resolve(timeInterval)
  const keys = findingUuidResolveKeys(uuid, time_range, allowedSources, recordType)
  if (keys.length === 0) return null

  const resolved = await Promise.all(
    keys.map(async (key) => ({ key, result: await resolveFindingEvents(key) })),
  )
  let picked: AlertEvent[] = []
  let errors: string[] = []
  for (const { result } of resolved) {
    if (result.events.length > picked.length) {
      picked = result.events
      errors = result.errors
    }
  }
  if (picked.length === 0) return null

  const entities = entitiesFromResolvedEvents(picked)
  return finishQueue(
    picked.filter(
      (event) => inResolvedInterval(event.time, time_range) && alertMatchesPdql(event, ast, entities),
    ),
    entities,
    [],
    undefined,
    errors,
    availableSources,
    astToEventSearch(ast).sort,
  )
}

function gatewayEntityRefs(entities: PdqlSearchEntity[]): Gw['schemas']['EntityRef'][] {
  const out: Gw['schemas']['EntityRef'][] = []
  const seen = new Set<string>()
  for (const entity of entities) {
    // MaxPatrol eventWhere supports host / ip / account only.
    const type =
      entity.type === 'user' || entity.type === 'account'
        ? 'account'
        : entity.type === 'host' || entity.type === 'ip'
          ? entity.type
          : null
    if (!type) continue
    const key = `${type}\0${entity.value}`
    if (seen.has(key)) continue
    seen.add(key)
    out.push({ type, value: entity.value })
  }
  return out
}

function finishEntityQueue(
  entities: Record<string, Entity>,
  sourceErrors: string[],
  availableSources: string[],
): QueueSearchResult {
  const order = Object.values(entities)
    .slice()
    .sort((a, b) => a.kind.localeCompare(b.kind) || a.label.localeCompare(b.label))
  return {
    alerts: {},
    correlations: {},
    queueOrder: order.map((entity) => ({ kind: 'entity' as const, id: entity.id })),
    entities,
    contextEvents: {},
    eventGroups: [],
    sourceErrors: [...new Set(sourceErrors)],
    availableSources,
    mockSources: [],
  }
}

async function searchEntitiesQueue(
  ast: QueryAst,
  timeInterval: TimeInterval,
  sourceIndices?: Record<string, string>,
): Promise<QueueSearchResult> {
  const sources = await capableSources('events')
  const allowedSources = sources.defaults.length ? sources.defaults : sources.available
  if (!allowedSources.length) {
    return emptyQueue(['Нет доступных online-источников events'], sources.available)
  }

  const entityParts = pdqlToSearchParts(ast)
  const eventParts = astToEventSearch(ast)
  const gatewayEntities = gatewayEntityRefs(entityParts.entities)
  if (gatewayEntities.length === 0 && !eventParts.filter) {
    return emptyQueue(
      ['Добавьте фильтр сущности (host / account / ip)'],
      sources.available,
    )
  }

  const limit = effectiveQueueLimit(ast)
  const { pageLimit, maxPages } = pagePlan(limit)
  const body: EventsBody = withSourceIndices({
    time_range: resolve(timeInterval),
    limit: pageLimit,
    sources: allowedSources,
  }, sourceIndices)
  if (eventParts.filter) body.filter = eventParts.filter
  if (gatewayEntities.length) body.entities = gatewayEntities

  const sourceErrors: string[] = []
  const events: Gw['schemas']['Event'][] = []
  const pageEntities: Gw['schemas']['Entity'][] = []
  let cursor: string | undefined
  for (let page = 0; page < maxPages && events.length < limit; page++) {
    const { data, error, response } = await gatewayClient.POST('/api/v1/events/search', {
      params: projectHeader(),
      body: { ...body, limit: Math.min(GATEWAY_PAGE_MAX, limit - events.length), cursor },
    })
    if (error || !data) throw unwrapError(error, response.status)
    events.push(...(data.events ?? []))
    pageEntities.push(...(data.entities ?? []))
    for (const err of data.source_errors ?? []) {
      sourceErrors.push(`${err.source}: ${err.message}`)
    }
    if (!data.next_cursor) break
    cursor = data.next_cursor
  }

  const { entities } = entitiesFromGateway(events, pageEntities)
  const wanted = entityParts.entities
  const filtered: Record<string, Entity> = {}
  for (const entity of Object.values(entities)) {
    if (wanted.length === 0) {
      filtered[entity.id] = entity
      continue
    }
    const match = wanted.some((item) => {
      const kind =
        item.type === 'user' || item.type === 'account'
          ? entity.kind === 'user' || entity.kind === 'account'
          : entity.kind === item.type
      return kind && entity.label.toLowerCase() === item.value.toLowerCase()
    })
    if (match) filtered[entity.id] = entity
  }
  // Always include the explicitly requested entities even if the page had no hits.
  for (const item of wanted) {
    if (item.type === 'process') continue
    const type = item.type === 'user' ? 'account' : item.type
    const mapped = mapGatewayEntity({
      type,
      value: item.value,
      attributes: {},
      sources: allowedSources.map((source_code) => ({
        source_code,
        source_entity_id: `${type}:${item.value}`,
        fetched_at: new Date().toISOString(),
      })),
    })
    const prev = filtered[mapped.id]
    filtered[mapped.id] = prev
      ? { ...prev, source: prev.source ?? mapped.source }
      : mapped
  }

  return finishEntityQueue(filtered, sourceErrors, sources.available)
}

async function searchEventsQueue(
  ast: QueryAst,
  timeInterval: TimeInterval,
  groupValues?: (string | null)[],
  sourceIndices?: Record<string, string>,
): Promise<QueueSearchResult> {
  const sources = await capableSources('events')
  const parts = astToEventSearch(ast, groupValues)
  const entityRefs = gatewayEntityRefs(pdqlToSearchParts(ast).entities)
  const hasGroups = ast.groups.length > 0
  const allowedSources = sourcesForEventSearch(
    sources.defaults.length ? sources.defaults : sources.available,
    parts.hasControls || hasGroups,
  )
  if (!allowedSources.length) {
    return emptyQueue(
      [
        parts.hasControls || hasGroups
          ? 'Нет SIEM-источников для PDQL-поиска событий'
          : 'Нет доступных online-источников events',
      ],
      sources.available,
    )
  }

  const finding = findingUuidFromAst(ast)
  if (finding) {
    const resolved = await resolveUuidFindingQueue(
      ast,
      finding.uuid,
      finding.recordType,
      timeInterval,
      allowedSources,
      sources.available,
    )
    if (resolved) return resolved
  }

  const sourceErrors: string[] = []
  let eventGroups: EventGroupItem[] = []
  if (hasGroups) {
    const aggregated = await aggregateEventsQueue(ast, timeInterval, allowedSources, sourceIndices)
    eventGroups = aggregated.groups
    sourceErrors.push(...aggregated.sourceErrors)
    if (!parts.group_by) {
      return {
        ...emptyQueue([...new Set(sourceErrors)], sources.available),
        eventGroups,
      }
    }
  }

  const limit = effectiveQueueLimit(ast)
  const { pageLimit, maxPages } = pagePlan(limit)
  const body: EventsBody = {
    time_range: resolve(timeInterval),
    limit: pageLimit,
    sources: allowedSources,
  }
  if (parts.filter) body.filter = parts.filter
  if (parts.sort) body.sort = parts.sort
  if (entityRefs.length) body.entities = entityRefs
  if (parts.group_by && parts.group_values) {
    body.group_by = parts.group_by
    body.group_values = parts.group_values
  }
  if (sourceIndices && Object.keys(sourceIndices).length > 0) body.source_indices = sourceIndices

  const events: Gw['schemas']['Event'][] = []
  const gatewayEntities: Gw['schemas']['Entity'][] = []
  let cursor: string | undefined
  let total: number | undefined
  for (let page = 0; page < maxPages && events.length < limit; page++) {
    const { data, error, response } = await gatewayClient.POST('/api/v1/events/search', {
      params: projectHeader(),
      body: { ...body, limit: Math.min(GATEWAY_PAGE_MAX, limit - events.length), cursor },
    })
    if (error || !data) throw unwrapError(error, response.status)
    events.push(...(data.events ?? []))
    gatewayEntities.push(...(data.entities ?? []))
    if (total === undefined) total = gatewaySearchTotal(data)
    for (const err of data.source_errors ?? []) {
      sourceErrors.push(`${err.source}: ${err.message}`)
    }
    if (!data.next_cursor) break
    cursor = data.next_cursor
  }
  if (events.length > limit) events.length = limit

  const { alertList, entities } = entitiesFromGateway(events, gatewayEntities)
  return finishQueue(
    alertList,
    entities,
    [],
    undefined,
    sourceErrors,
    sources.available,
    parts.sort,
    eventGroups,
    total,
  )
}

async function searchEventQuery(
  query: EventQuery,
  timeInterval: TimeInterval,
  groupValues: (string | null)[] | undefined,
  sourcesMeta: EventSourceMeta[],
  sourceIndices?: Record<string, string>,
): Promise<QueueSearchResult> {
  const sources = await capableSources('events')
  const described = describeEventQuery(query, sourcesMeta, groupValues)
  if (described.error) throw new Error(described.error)
  const online = sources.defaults.length ? sources.defaults : sources.available
  const allowed = described.language
    ? (described.sources ?? []).filter((code) => online.includes(code))
    : online
  if (!allowed.length) {
    return emptyQueue(
      [
        described.language
          ? 'Нет подключённых источников для выбранного языка'
          : 'Нет доступных online-источников events',
      ],
      sources.available,
    )
  }

  if (described.language === 'pt_pdql' && described.nativeAst) {
    const finding = findingUuidFromAst(described.nativeAst)
    if (finding) {
      const resolved = await resolveUuidFindingQueue(
        described.nativeAst,
        finding.uuid,
        finding.recordType,
        timeInterval,
        allowed,
        sources.available,
      )
      if (resolved) return resolved
    }
  }

  const sourceErrors: string[] = []
  let eventGroups: EventGroupItem[] = []
  const commonFilter =
    described.hosts.length || described.ips.length
      ? {
          ...(described.hosts.length ? { hosts: described.hosts } : {}),
          ...(described.ips.length ? { ips: described.ips } : {}),
        }
      : undefined
  if (described.aggregateGroupBy && described.language) {
    const aggregate: AggregateBody = withSourceIndices({
      time_range: resolve(timeInterval),
      limit: described.limit,
      sources: allowed,
      group_by: described.aggregateGroupBy,
    }, sourceIndices)
    if (commonFilter) aggregate.common_filter = commonFilter
    if (described.language) aggregate.filter_language = described.language
    if (described.filter) aggregate.filter = described.filter
    const { data, error, response } = await gatewayClient.POST('/api/v1/events/aggregate', {
      params: projectHeader(),
      body: aggregate,
    })
    if (error || !data) throw unwrapError(error, response.status)
    eventGroups = mergeEventGroups(data.groups ?? [])
    for (const err of data.source_errors ?? []) sourceErrors.push(`${err.source}: ${err.message}`)
    if (!described.group_by) {
      return { ...emptyQueue([...new Set(sourceErrors)], sources.available), eventGroups }
    }
  }

  const limit = described.limit
  const { pageLimit, maxPages } = pagePlan(limit)
  const body: EventsBody = {
    time_range: resolve(timeInterval),
    limit: pageLimit,
    sources: allowed,
  }
  if (commonFilter) body.common_filter = commonFilter
  if (described.language) body.filter_language = described.language
  if (described.filter) body.filter = described.filter
  if (described.columns) body.columns = described.columns
  if (described.sort) body.sort = described.sort
  const levelBucket =
    described.language === 'wazuh_dql' &&
    described.group_by?.length === 1 &&
    described.group_by[0] === 'rule.level'
      ? ruleLevelBucketClause(described.group_values?.[0])
      : null
  if (levelBucket) {
    // One group value cannot name a severity bucket. The range filters the
    // event page only; the aggregate above stays split by raw rule.level.
    body.filter = described.filter ? `(${described.filter}) AND (${levelBucket})` : levelBucket
  } else if (described.group_by && described.group_values) {
    body.group_by = described.group_by
    body.group_values = described.group_values
  }
  if (sourceIndices && Object.keys(sourceIndices).length > 0) body.source_indices = sourceIndices

  const events: Gw['schemas']['Event'][] = []
  const gatewayEntities: Gw['schemas']['Entity'][] = []
  let cursor: string | undefined
  let total: number | undefined
  for (let page = 0; page < maxPages && events.length < limit; page++) {
    const { data, error, response } = await gatewayClient.POST('/api/v1/events/search', {
      params: projectHeader(),
      body: { ...body, limit: Math.min(GATEWAY_PAGE_MAX, limit - events.length), cursor },
    })
    if (error || !data) throw unwrapError(error, response.status)
    events.push(...(data.events ?? []))
    gatewayEntities.push(...(data.entities ?? []))
    if (total === undefined) total = gatewaySearchTotal(data)
    for (const err of data.source_errors ?? []) {
      sourceErrors.push(`${err.source}: ${err.message}`)
    }
    if (!data.next_cursor) break
    cursor = data.next_cursor
  }
  if (events.length > limit) events.length = limit

  const { alertList, entities } = entitiesFromGateway(events, gatewayEntities)
  return finishQueue(
    alertList,
    entities,
    [],
    undefined,
    sourceErrors,
    sources.available,
    described.sort,
    eventGroups,
    total,
  )
}

async function searchEntitiesFromEventQuery(
  query: EventQuery,
  timeInterval: TimeInterval,
  groupValues: (string | null)[] | undefined,
  sourcesMeta: EventSourceMeta[],
  sourceIndices?: Record<string, string>,
): Promise<QueueSearchResult> {
  const sources = await capableSources('events')
  const described = describeEventQuery(query, sourcesMeta, groupValues)
  if (described.error) throw new Error(described.error)
  const online = sources.defaults.length ? sources.defaults : sources.available
  if (!eventQueryHasEntityScope(query, sourcesMeta)) {
    return emptyQueue(['Добавьте фильтр сущности (host / account / ip)'], sources.available)
  }
  const allowed = described.language
    ? (described.sources ?? []).filter((code) => online.includes(code))
    : online
  if (!allowed.length) {
    return emptyQueue(
      [
        described.language
          ? 'Нет подключённых источников для выбранного языка'
          : 'Нет доступных online-источников events',
      ],
      sources.available,
    )
  }

  const commonFilter =
    described.hosts.length || described.ips.length
      ? {
          ...(described.hosts.length ? { hosts: described.hosts } : {}),
          ...(described.ips.length ? { ips: described.ips } : {}),
        }
      : undefined
  const limit = described.limit
  const { pageLimit, maxPages } = pagePlan(limit)
  const body: EventsBody = {
    time_range: resolve(timeInterval),
    limit: pageLimit,
    sources: allowed,
  }
  if (commonFilter) body.common_filter = commonFilter
  if (described.language) body.filter_language = described.language
  if (described.filter) body.filter = described.filter
  if (described.sort) body.sort = described.sort
  const levelBucket =
    described.language === 'wazuh_dql' &&
    described.group_by?.length === 1 &&
    described.group_by[0] === 'rule.level'
      ? ruleLevelBucketClause(described.group_values?.[0])
      : null
  if (levelBucket) {
    body.filter = described.filter ? `(${described.filter}) AND (${levelBucket})` : levelBucket
  } else if (described.group_by && described.group_values) {
    body.group_by = described.group_by
    body.group_values = described.group_values
  }
  if (sourceIndices && Object.keys(sourceIndices).length > 0) body.source_indices = sourceIndices

  const sourceErrors: string[] = []
  const events: Gw['schemas']['Event'][] = []
  const pageEntities: Gw['schemas']['Entity'][] = []
  let cursor: string | undefined
  for (let page = 0; page < maxPages && events.length < limit; page++) {
    const { data, error, response } = await gatewayClient.POST('/api/v1/events/search', {
      params: projectHeader(),
      body: { ...body, limit: Math.min(GATEWAY_PAGE_MAX, limit - events.length), cursor },
    })
    if (error || !data) throw unwrapError(error, response.status)
    events.push(...(data.events ?? []))
    pageEntities.push(...(data.entities ?? []))
    for (const err of data.source_errors ?? []) {
      sourceErrors.push(`${err.source}: ${err.message}`)
    }
    if (!data.next_cursor) break
    cursor = data.next_cursor
  }
  if (events.length > limit) events.length = limit

  const { entities } = entitiesFromGateway(events, pageEntities)
  return finishEntityQueue(entities, sourceErrors, sources.available)
}

export async function searchQueue(
  ast: QueryAst,
  timeInterval: TimeInterval,
  queueSource: QueueSource = DEFAULT_QUEUE_SOURCE,
  groupValues?: (string | null)[],
  eventQuery?: EventQuery,
  sourceIndices?: Record<string, string>,
): Promise<QueueSearchResult> {
  if (queueSource === 'entities' && eventQuery && eventQueryHasEntityScope(eventQuery)) {
    const sourcesMeta = await loadEventFields()
    const effective = eventTimeInterval(eventQuery, timeInterval, sourcesMeta)
    const rewritten = JSON.stringify(effective) !== JSON.stringify(timeInterval)
    const result = await searchEntitiesFromEventQuery(eventQuery, effective, groupValues, sourcesMeta, sourceIndices)
    return rewritten ? { ...result, effectiveTimeInterval: effective } : result
  }
  if (queueSource === 'events' && eventQuery) {
    const sourcesMeta = await loadEventFields()
    const effective = eventTimeInterval(eventQuery, timeInterval, sourcesMeta)
    const rewritten = JSON.stringify(effective) !== JSON.stringify(timeInterval)
    const result = await searchEventQuery(eventQuery, effective, groupValues, sourcesMeta, sourceIndices)
    return rewritten ? { ...result, effectiveTimeInterval: effective } : result
  }
  const { interval: effective, rewritten } = timeIntervalFromAst(ast, timeInterval)
  if (queueSource === 'events') {
    const result = await searchEventsQueue(ast, effective, groupValues, sourceIndices)
    return rewritten ? { ...result, effectiveTimeInterval: effective } : result
  }
  if (queueSource === 'entities') {
    const result = await searchEntitiesQueue(ast, effective, sourceIndices)
    return rewritten ? { ...result, effectiveTimeInterval: effective } : result
  }
  const chips = astToFilterChips(ast)
  const query = pdqlToSearchParts(ast).query
  // Findings have no PDQL filter on the wire — PDQL `time` ∩ wide → time_range → IM detectedAt.
  const result = await searchFindingsQueue(
    chips,
    effective,
    query,
    queueSource,
    astToEventSearch(ast).sort,
    effectiveQueueLimit(ast),
  )
  return rewritten ? { ...result, effectiveTimeInterval: effective } : result
}

function alertFromGatewayEvent(event: Gw['schemas']['Event']): AlertEvent {
  const entityIds: string[] = []
  for (const mention of event.entities ?? []) {
    if (!mention.type || !mention.value) continue
    entityIds.push(mapGatewayEntity({
      type: mention.type,
      value: mention.value,
      attributes: {},
      sources: [],
    }).id)
  }
  return mapGatewayEvent(event, entityIds)
}

function contextErrorMessages(data: Gw['schemas']['ResolveContextResponse']): string[] {
  const out: string[] = []
  for (const err of data.source_errors ?? []) {
    out.push(`${err.source}: ${err.message}`)
  }
  for (const resolution of data.resolutions ?? []) {
    for (const err of resolution.errors ?? []) {
      out.push(`${err.source}: ${err.message}`)
    }
  }
  return [...new Set(out)]
}

export type { FindingResolveResult }
export { clearFindingResolveCache } from './findingResolveCache'

export async function resolveFindingEvents(
  key: FindingResolveKey,
  options: { force?: boolean } = {},
): Promise<FindingResolveResult> {
  const projectId = getProjectId()
  if (!projectId) throw new Error('Проект не выбран')
  const cacheKey = findingResolveCacheKey(projectId, key)
  return findingResolveCache.getOrLoad(
    cacheKey,
    async () => {
      const { data, error, response } = await gatewayClient.POST('/api/v1/context/resolve', {
        params: projectHeader(),
        body: {
          findings: [findingRefBody(key)],
        },
      })
      if (error || !data) throw unwrapError(error, response.status)
      const root = (data.findings ?? []).find(
        (finding) =>
          finding.ref.source_code === key.source_code &&
          finding.ref.record_type === key.record_type &&
          finding.ref.external_id === key.external_id,
      )
      const mentions = root?.entities ?? []
      return {
        events: pickFindingChildEvents((data.events ?? []).map(alertFromGatewayEvent), key),
        accounts: pickFindingAccounts(mentions),
        hosts: pickFindingHosts(mentions),
        errors: contextErrorMessages(data),
      }
    },
    {
      force: options.force,
      shouldCache: (result) => !isFindingResolveSoftFail(result),
    },
  )
}

export async function lookupEntity(type: string, value: string): Promise<string> {
  const { data, error, response } = await gatewayClient.POST('/api/v1/entities/lookup', {
    params: projectHeader(),
    body: {
      entity: { type, value },
      time_range: resolveTimeRange('90d', '', ''),
    },
  })
  if (error || !data) throw unwrapError(error, response.status)
  if (data.verdicts?.length) {
    return data.verdicts
      .map((v) => `${v.provider}: ${v.value}${v.confidence != null ? ` (${v.confidence})` : ''}`)
      .join('\n')
  }
  if (data.entities?.length) {
    return data.entities
      .map((e) => `${e.type}:${e.value} · ${JSON.stringify(e.attributes ?? {})}`)
      .join('\n')
  }
  const errors = (data.source_errors ?? []).map((e) => `${e.source}: ${e.message}`)
  return errors.length ? errors.join('\n') : 'Нет данных репутации'
}

export async function analyzeArtifact(name: string, sha256?: string): Promise<string> {
  const { data, error, response } = await gatewayClient.POST('/api/v1/artifact-analyses', {
    params: projectHeader(),
    body: {
      source: 'pt-sandbox',
      artifact: {
        name,
        hashes: sha256 ? { sha256 } : undefined,
      },
    },
  })
  if (error || !data) throw unwrapError(error, response.status)
  return `Песочница ${data.status}: ${data.verdict.value} (${data.verdict.provider}, ${data.verdict.confidence}) · ${data.artifact.name}`
}
