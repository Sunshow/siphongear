export type CompareOp = 'lt' | 'lte' | 'gt' | 'gte' | 'eq' | 'ne'

export interface RuleCondition {
  type: 'compare'
  op: CompareOp
  value: number
}

export interface RuleAction {
  type: 'indicator_color'
}

export interface RuleTargetIndicator {
  id: number
  key: string
  name: string
  unit: string
  collector_id: number
  collector_name: string
  site_id: number
  site_name: string
}

export interface RuleRow {
  id: number
  name: string
  enabled: boolean
  priority: number
  indicator_key: string
  target_type: 'all' | 'tags' | 'indicator'
  target_tags: string
  target_tags_arr: string[] | null
  target_indicator_id: number
  target_indicator?: RuleTargetIndicator | null
  exclude_tags: string
  exclude_tags_arr: string[] | null
  conditions: RuleCondition[] | null
  actions: RuleAction[] | null
  notify_channel_ids: string
  notify_channel_ids_arr: number[] | null
  notify_title_tpl: string
  notify_body_tpl: string
  created_at?: string
  updated_at?: string
}

export interface NotifyChannelOption {
  id: number
  name: string
  type: string
  enabled: boolean
}

export interface DashboardCard {
  collector_id: number
  collector_name: string
  schedule_type?: string
  site_id: number
  site_name: string
  site_base_url: string
  indicator_id: number
  key: string
  name: string
  type: string
  unit: string
  display: string
  value_num: number | null
  value_str: string | null
  value_json: string | null
  ts: string | null
  prev_value_num: number | null
  prev_value_str: string | null
  prev_value_json: string | null
  prev_ts: string | null
  site_tags: string[] | null
  matched_rule: { id: number; name: string; severity: string; actions: string[] } | null
  last_status: string
}

export const OP_OPTIONS: { value: CompareOp; label: string }[] = [
  { value: 'lt', label: '<' },
  { value: 'lte', label: '≤' },
  { value: 'gt', label: '>' },
  { value: 'gte', label: '≥' },
  { value: 'eq', label: '=' },
  { value: 'ne', label: '≠' }
]

export function opLabel(op: string): string {
  const o = OP_OPTIONS.find(x => x.value === op)
  return o ? o.label : op
}

export function formatRuleCondition(r: Pick<RuleRow, 'conditions'>): string {
  const c = r.conditions?.[0]
  if (!c) return '—'
  return `${opLabel(c.op)} ${c.value}`
}

export function evaluateCompare(op: string, a: number, b: number): boolean {
  switch (op) {
    case 'lt': return a < b
    case 'lte': return a <= b
    case 'gt': return a > b
    case 'gte': return a >= b
    case 'eq': return a === b
    case 'ne': return a !== b
    default: return false
  }
}

export function evaluateConditions(conds: RuleCondition[] | null | undefined, value: number | null | undefined): boolean {
  if (!conds?.length || value === null || value === undefined || Number.isNaN(value)) {
    return false
  }
  for (const c of conds) {
    if (c.type !== 'compare') return false
    if (!evaluateCompare(c.op, value, c.value)) return false
  }
  return true
}

export function tagsIntersect(a?: string[] | null, b?: string[] | null): boolean {
  if (!a?.length || !b?.length) return false
  const set = new Set(a)
  for (const t of b) {
    if (set.has(t)) return true
  }
  return false
}

export function matchesSharedRule(rule: RuleRow, card: Pick<DashboardCard, 'key' | 'site_tags'>): boolean {
  if (!rule.enabled) return false
  if (rule.indicator_key !== card.key) return false
  if (rule.target_type === 'all') {
    // matches all sites unless excluded
  } else if (rule.target_type === 'tags') {
    if (!tagsIntersect(rule.target_tags_arr, card.site_tags)) return false
  } else {
    return false
  }
  if (rule.exclude_tags_arr?.length && tagsIntersect(rule.exclude_tags_arr, card.site_tags)) {
    return false
  }
  return true
}

export function isNumericCard(card: Pick<DashboardCard, 'type' | 'value_num'>): boolean {
  if (card.type === 'number') return true
  return !card.type && card.value_num !== null && card.value_num !== undefined
}

export interface CardRulesInfo {
  dedicated: RuleRow[]
  enabledDedicated: RuleRow[]
  inherited: RuleRow[]
  overridden: boolean
  active: RuleRow[]
}

export function getCardRules(card: DashboardCard, allRules: RuleRow[]): CardRulesInfo {
  const dedicated: RuleRow[] = []
  const enabledDedicated: RuleRow[] = []
  const inherited: RuleRow[] = []
  for (const r of allRules) {
    if (r.target_type === 'indicator') {
      if (r.target_indicator_id === card.indicator_id) {
        dedicated.push(r)
        if (r.enabled) enabledDedicated.push(r)
      }
    } else if (matchesSharedRule(r, card)) {
      inherited.push(r)
    }
  }
  const overridden = enabledDedicated.length > 0
  return {
    dedicated,
    enabledDedicated,
    inherited,
    overridden,
    active: overridden ? enabledDedicated : inherited
  }
}

export function formatRuleTargetScope(rule: RuleRow): string {
  if (rule.target_type === 'indicator') {
    const ti = rule.target_indicator
    if (ti) {
      const site = ti.site_name || (ti.site_id ? `Site #${ti.site_id}` : '')
      const ind = ti.name || ti.key
      return site ? `${site} · ${ind}` : ind
    }
    return `Indicator #${rule.target_indicator_id}`
  }
  const ex = rule.exclude_tags_arr || []
  let base = rule.target_type === 'all'
    ? 'All sites'
    : `Tags: ${(rule.target_tags_arr || []).join(', ') || '(none)'}`
  if (ex.length) base += ` · excl: ${ex.join(', ')}`
  return base
}
