<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '@/api'
import ResponsiveTable, { type RTColumn } from '@/components/ResponsiveTable.vue'
import {
  OP_OPTIONS,
  formatRuleCondition,
  isNumericCard,
  type CompareOp,
  type DashboardCard,
  type NotifyChannelOption,
  type RuleAction,
  type RuleRow,
  type RuleTargetIndicator
} from '@/utils/rules'

interface IndicatorOption {
  id: number
  key: string
  name: string
  unit: string
  collector_name: string
  site_name: string
  label: string
}

const ACTION_OPTIONS = [
  { value: 'indicator_color', label: 'Indicator color (warning)' }
]

const rows = ref<RuleRow[]>([])
const dialog = ref(false)
const indicatorKeys = ref<string[]>([])
const indicatorOptions = ref<IndicatorOption[]>([])
const editingTargetIndicator = ref<RuleTargetIndicator | null>(null)
const allSiteTags = ref<string[]>([])
const channels = ref<NotifyChannelOption[]>([])
const tagInput = ref('')
const tagInputVisible = ref(false)
const tagInputRef = ref<any>(null)
const exTagInput = ref('')
const exTagInputVisible = ref(false)
const exTagInputRef = ref<any>(null)

const form = reactive({
  id: 0,
  name: '',
  enabled: true,
  priority: 100,
  indicator_key: '',
  target_type: 'all' as 'all' | 'tags' | 'indicator',
  target_tags: [] as string[],
  target_indicator_id: undefined as number | undefined,
  exclude_tags: [] as string[],
  cond_op: 'lt' as CompareOp,
  cond_value: 0,
  action_type: 'indicator_color' as RuleAction['type'],
  notify_channel_ids: [] as number[],
  notify_title_tpl: '',
  notify_body_tpl: ''
})

const previewDialog = ref(false)
const previewLoading = ref(false)
const previewResult = ref<{ title: string; body: string; severity: string; title_err: string; body_err: string } | null>(null)
const previewSeverity = ref<'alert' | 'recovery'>('alert')

const columns: RTColumn[] = [
  { key: 'id', label: 'ID', width: 60, hideOnMobile: true },
  { key: 'name', label: 'Name', primary: true, minWidth: 160, slot: 'name' },
  { key: 'indicator_key', label: 'Indicator', width: 110 },
  { key: 'condition', label: 'Condition', width: 100, slot: 'condition' },
  { key: 'action', label: 'Action', width: 150, slot: 'action' },
  { key: 'notify', label: 'Notify', width: 130, slot: 'notify' },
  { key: 'target', label: 'Target', minWidth: 170, slot: 'target' },
  { key: 'priority', label: 'Prio', width: 64 },
  { key: 'enabled', label: 'On', width: 68, slot: 'enabled' },
  { key: 'actions', label: 'Actions', slot: 'actions', width: 120 }
]

function formatIndicatorOptionLabel(item: {
  site_name?: string
  collector_name?: string
  name?: string
  key: string
  unit?: string
}): string {
  const site = item.site_name || ''
  const ind = item.name || item.key
  const unit = item.unit ? ` (${item.unit})` : ''
  const col = item.collector_name && item.collector_name !== site ? ` · ${item.collector_name}` : ''
  return `${site ? `${site} · ` : ''}${ind}${unit} [${item.key}]${col}`
}

const selectableIndicators = computed<IndicatorOption[]>(() => {
  const list = [...indicatorOptions.value]
  const cur = editingTargetIndicator.value
  if (cur && !list.some(x => x.id === cur.id)) {
    list.unshift({
      id: cur.id,
      key: cur.key,
      name: cur.name,
      unit: cur.unit,
      collector_name: cur.collector_name,
      site_name: cur.site_name,
      label: formatIndicatorOptionLabel(cur)
    })
  }
  return list
})

function conditionSummary(r: RuleRow): string {
  return formatRuleCondition(r)
}

function actionSummary(r: RuleRow): string {
  const a = r.actions?.[0]
  if (!a) return '—'
  const o = ACTION_OPTIONS.find(x => x.value === a.type)
  return o ? o.label : a.type
}

function indicatorTargetLabel(r: RuleRow): string {
  const ti = r.target_indicator
  if (!ti) return `Indicator #${r.target_indicator_id}`
  const site = ti.site_name || (ti.site_id ? `Site #${ti.site_id}` : '')
  const ind = ti.name || ti.key
  return site ? `${site} · ${ind}` : ind
}

function indicatorTargetTitle(r: RuleRow): string {
  const ti = r.target_indicator
  if (!ti) return `Indicator #${r.target_indicator_id}`
  return formatIndicatorOptionLabel(ti)
}

const channelMap = computed(() => {
  const m: Record<number, { name: string; enabled: boolean }> = {}
  for (const c of channels.value) m[c.id] = { name: c.name, enabled: c.enabled }
  return m
})

async function reload() {
  rows.value = await api.rules.list()
}

async function loadHints() {
  try {
    const cards: DashboardCard[] = await api.dashboard()
    const keys = new Set<string>()
    const opts: IndicatorOption[] = []
    for (const c of cards) {
      if (c.key) keys.add(c.key)
      if (isNumericCard(c)) {
        opts.push({
          id: c.indicator_id,
          key: c.key,
          name: c.name,
          unit: c.unit,
          collector_name: c.collector_name,
          site_name: c.site_name,
          label: formatIndicatorOptionLabel(c)
        })
      }
    }
    indicatorKeys.value = [...keys].sort()
    indicatorOptions.value = opts.sort((a, b) => a.label.localeCompare(b.label))
  } catch {}
  try {
    const sites: any[] = await api.sites.list()
    const tags = new Set<string>()
    for (const s of sites) {
      if (!s.tags) continue
      for (const part of String(s.tags).split(',')) {
        const t = part.trim()
        if (t) tags.add(t)
      }
    }
    allSiteTags.value = [...tags].sort()
  } catch {}
  try {
    channels.value = await api.notify.channels.list()
  } catch {}
}

function openCreate() {
  editingTargetIndicator.value = null
  Object.assign(form, {
    id: 0,
    name: '',
    enabled: true,
    priority: 100,
    indicator_key: '',
    target_type: 'all',
    target_tags: [],
    target_indicator_id: undefined,
    exclude_tags: [],
    cond_op: 'lt',
    cond_value: 0,
    action_type: 'indicator_color',
    notify_channel_ids: [],
    notify_title_tpl: '',
    notify_body_tpl: ''
  })
  tagInput.value = ''
  tagInputVisible.value = false
  exTagInput.value = ''
  exTagInputVisible.value = false
  dialog.value = true
}

function openEdit(row: RuleRow) {
  const c = row.conditions?.[0]
  const a = row.actions?.[0]
  editingTargetIndicator.value = row.target_indicator || null
  Object.assign(form, {
    id: row.id,
    name: row.name,
    enabled: row.enabled,
    priority: row.priority,
    indicator_key: row.indicator_key,
    target_type: row.target_type,
    target_tags: [...(row.target_tags_arr || [])],
    target_indicator_id: row.target_indicator_id || undefined,
    exclude_tags: [...(row.exclude_tags_arr || [])],
    cond_op: c?.op || 'lt',
    cond_value: c?.value ?? 0,
    action_type: a?.type || 'indicator_color',
    notify_channel_ids: [...(row.notify_channel_ids_arr || [])],
    notify_title_tpl: row.notify_title_tpl || '',
    notify_body_tpl: row.notify_body_tpl || ''
  })
  tagInput.value = ''
  tagInputVisible.value = false
  exTagInput.value = ''
  exTagInputVisible.value = false
  dialog.value = true
}

function onIndicatorSelect(id: number) {
  const opt = selectableIndicators.value.find(x => x.id === id)
  if (opt) {
    form.indicator_key = opt.key
  }
}

watch(() => form.target_type, t => {
  if (t === 'indicator' && form.target_indicator_id) {
    onIndicatorSelect(form.target_indicator_id)
  }
})

function showTagInput() {
  tagInputVisible.value = true
  nextTick(() => tagInputRef.value?.focus?.())
}

function commitTagInput() {
  const v = tagInput.value.trim()
  if (v && !form.target_tags.includes(v)) {
    form.target_tags.push(v)
  }
  tagInput.value = ''
  tagInputVisible.value = false
}

function onTagInputKey(e: KeyboardEvent) {
  if (e.key === ',') {
    e.preventDefault()
    commitTagInput()
    tagInputVisible.value = true
    nextTick(() => tagInputRef.value?.focus?.())
  } else if (e.key === 'Backspace' && tagInput.value === '' && form.target_tags.length) {
    form.target_tags.pop()
  }
}

function removeTag(t: string) {
  form.target_tags = form.target_tags.filter(x => x !== t)
}

function pickSuggestedTag(t: string) {
  if (!form.target_tags.includes(t)) form.target_tags.push(t)
}

const suggestedTagsRemaining = computed(() =>
  allSiteTags.value.filter(t => !form.target_tags.includes(t))
)

function showExTagInput() {
  exTagInputVisible.value = true
  nextTick(() => exTagInputRef.value?.focus?.())
}

function commitExTagInput() {
  const v = exTagInput.value.trim()
  if (v && !form.exclude_tags.includes(v)) {
    form.exclude_tags.push(v)
  }
  exTagInput.value = ''
  exTagInputVisible.value = false
}

function onExTagInputKey(e: KeyboardEvent) {
  if (e.key === ',') {
    e.preventDefault()
    commitExTagInput()
    exTagInputVisible.value = true
    nextTick(() => exTagInputRef.value?.focus?.())
  } else if (e.key === 'Backspace' && exTagInput.value === '' && form.exclude_tags.length) {
    form.exclude_tags.pop()
  }
}

function removeExTag(t: string) {
  form.exclude_tags = form.exclude_tags.filter(x => x !== t)
}

function pickSuggestedExTag(t: string) {
  if (!form.exclude_tags.includes(t)) form.exclude_tags.push(t)
}

const suggestedExTagsRemaining = computed(() =>
  allSiteTags.value.filter(t => !form.exclude_tags.includes(t))
)

async function save() {
  if (!form.name.trim()) {
    ElMessage.error('name is required')
    return
  }
  if (form.target_type === 'indicator') {
    if (!form.target_indicator_id) {
      ElMessage.error('select a target indicator')
      return
    }
  } else if (!form.indicator_key.trim()) {
    ElMessage.error('indicator key is required')
    return
  }
  if (tagInput.value.trim()) commitTagInput()
  if (exTagInput.value.trim()) commitExTagInput()
  if (form.target_type === 'tags' && form.target_tags.length === 0) {
    ElMessage.error('select at least one tag, or switch target to "All sites"')
    return
  }
  const body = {
    name: form.name.trim(),
    enabled: form.enabled,
    priority: Number(form.priority) || 0,
    indicator_key: form.indicator_key.trim(),
    target_type: form.target_type,
    target_tags: form.target_type === 'tags' ? form.target_tags : [],
    target_indicator_id: form.target_type === 'indicator' ? (form.target_indicator_id || 0) : 0,
    exclude_tags: form.target_type === 'indicator' ? [] : form.exclude_tags,
    conditions: [{ type: 'compare', op: form.cond_op, value: Number(form.cond_value) }],
    actions: [{ type: form.action_type }],
    notify_channel_ids: form.notify_channel_ids,
    notify_title_tpl: form.notify_title_tpl,
    notify_body_tpl: form.notify_body_tpl
  }
  try {
    if (form.id) await api.rules.update(form.id, body)
    else await api.rules.create(body)
    dialog.value = false
    await reload()
    ElMessage.success('saved')
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'save failed')
  }
}

async function remove(row: RuleRow) {
  await ElMessageBox.confirm(`Delete rule "${row.name}"?`, 'Confirm')
  await api.rules.remove(row.id)
  await reload()
}

async function toggleEnabled(row: RuleRow) {
  try {
    const fresh = await api.rules.get(row.id)
    const body = {
      name: fresh.name,
      enabled: !fresh.enabled,
      priority: fresh.priority,
      indicator_key: fresh.indicator_key,
      target_type: fresh.target_type,
      target_tags: fresh.target_tags_arr || [],
      target_indicator_id: fresh.target_indicator_id || 0,
      exclude_tags: fresh.exclude_tags_arr || [],
      conditions: fresh.conditions || [],
      actions: fresh.actions || [],
      notify_channel_ids: fresh.notify_channel_ids_arr || [],
      notify_title_tpl: fresh.notify_title_tpl || '',
      notify_body_tpl: fresh.notify_body_tpl || ''
    }
    await api.rules.update(row.id, body)
    await reload()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'toggle failed')
  }
}

async function previewNotify() {
  previewLoading.value = true
  previewResult.value = null
  try {
    const res = await api.rules.previewNotify({
      title_tpl: form.notify_title_tpl,
      body_tpl: form.notify_body_tpl,
      severity: previewSeverity.value
    })
    previewResult.value = res
    previewDialog.value = true
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'preview failed')
  } finally {
    previewLoading.value = false
  }
}

onMounted(async () => {
  await Promise.all([reload(), loadHints()])
})
</script>

<template>
  <div>
    <div class="page-bar">
      <div>
        <h2>Rules</h2>
        <div class="subtitle">Threshold rules visually flag indicators on the Dashboard.</div>
      </div>
      <div class="page-bar-actions">
        <el-button type="primary" @click="openCreate">New Rule</el-button>
      </div>
    </div>

    <ResponsiveTable :rows="rows" :columns="columns" row-key="id">
      <template #name="{ row }">
        <span :class="{ 'rule-disabled': !row.enabled }">{{ row.name }}</span>
      </template>
      <template #condition="{ row }">{{ conditionSummary(row) }}</template>
      <template #action="{ row }">{{ actionSummary(row) }}</template>
      <template #notify="{ row }">
        <span v-if="!(row.notify_channel_ids_arr || []).length" class="tag-cell-empty">—</span>
        <span v-else>
          <el-tag
            v-for="id in row.notify_channel_ids_arr || []"
            :key="id"
            size="small"
            effect="plain"
            class="tag-cell-item"
            :type="channelMap[id]?.enabled === false ? 'info' : ''"
          >{{ channelMap[id]?.name || `#${id}` }}</el-tag>
        </span>
      </template>
      <template #target="{ row }">
        <div class="target-cell">
          <div>
            <span v-if="row.target_type === 'all'">All sites</span>
            <span v-else-if="row.target_type === 'indicator'" class="target-indicator">
              <el-tag size="small" effect="plain" type="primary" class="tag-cell-item">Card</el-tag>
              <span class="target-indicator-label" :title="indicatorTargetTitle(row)">
                {{ indicatorTargetLabel(row) }}
              </span>
            </span>
            <span v-else>
              <el-tag
                v-for="t in row.target_tags_arr || []"
                :key="t"
                size="small"
                effect="plain"
                class="tag-cell-item"
              >{{ t }}</el-tag>
              <span v-if="!(row.target_tags_arr || []).length" class="tag-cell-empty">(none)</span>
            </span>
          </div>
          <div v-if="row.target_type !== 'indicator' && (row.exclude_tags_arr || []).length" class="target-excl">
            <span class="tag-cell-empty">excl:</span>
            <el-tag
              v-for="t in row.exclude_tags_arr || []"
              :key="t"
              size="small"
              effect="plain"
              type="info"
              class="tag-cell-item"
            >{{ t }}</el-tag>
          </div>
        </div>
      </template>
      <template #enabled="{ row }">
        <el-switch :model-value="row.enabled" @click.stop="toggleEnabled(row)" />
      </template>
      <template #actions="{ row }">
        <el-button link @click="openEdit(row)">Edit</el-button>
        <el-button link type="danger" @click="remove(row)">Delete</el-button>
      </template>
    </ResponsiveTable>

    <el-dialog v-model="dialog" :title="form.id ? 'Edit Rule' : 'New Rule'" width="640px">
      <el-form label-width="120px">
        <el-form-item label="Name">
          <el-input v-model="form.name" placeholder="e.g., balance low" />
        </el-form-item>

        <el-form-item label="Enabled">
          <el-switch v-model="form.enabled" />
        </el-form-item>

        <el-form-item label="Priority">
          <el-input-number v-model="form.priority" :min="0" :max="9999" :step="10" />
          <span class="form-hint">Smaller priority is evaluated first.</span>
        </el-form-item>

        <el-form-item label="Indicator key">
          <el-autocomplete
            v-model="form.indicator_key"
            :disabled="form.target_type === 'indicator'"
            :fetch-suggestions="(q: string, cb: any) => cb(
              indicatorKeys
                .filter(k => !q || k.toLowerCase().includes(q.toLowerCase()))
                .map(k => ({ value: k }))
            )"
            placeholder="e.g., balance"
            style="width: 240px"
          />
          <span v-if="form.target_type === 'indicator'" class="form-hint">
            Bound to the selected indicator below.
          </span>
        </el-form-item>

        <el-form-item label="Condition">
          <div class="cond-row">
            <span class="lhs">value</span>
            <el-select v-model="form.cond_op" style="width: 100px">
              <el-option
                v-for="op in OP_OPTIONS"
                :key="op.value"
                :value="op.value"
                :label="op.label"
              />
            </el-select>
            <el-input-number v-model="form.cond_value" :step="1" controls-position="right" />
          </div>
        </el-form-item>

        <el-form-item label="Action">
          <el-select v-model="form.action_type" style="width: 280px">
            <el-option
              v-for="a in ACTION_OPTIONS"
              :key="a.value"
              :value="a.value"
              :label="a.label"
            />
          </el-select>
        </el-form-item>

        <el-form-item label="Notify">
          <el-select
            v-model="form.notify_channel_ids"
            multiple
            collapse-tags
            collapse-tags-tooltip
            placeholder="Select notification channels"
            style="width: 100%"
          >
            <el-option
              v-for="ch in channels"
              :key="ch.id"
              :value="ch.id"
              :label="`${ch.name} (${ch.type})${ch.enabled ? '' : ' · disabled'}`"
              :disabled="!ch.enabled"
            />
          </el-select>
          <div class="form-hint" style="margin-left: 0; margin-top: 4px">
            Notifications fire only on transition: OK→alert and alert→OK.
          </div>
        </el-form-item>

        <el-collapse v-if="form.notify_channel_ids.length" class="tpl-collapse">
          <el-collapse-item>
            <template #title>
              <span class="tpl-collapse-title">Notification template (optional)</span>
            </template>
            <el-form-item label="Title template">
              <el-input
                v-model="form.notify_title_tpl"
                placeholder="[ALERT] {{.Collector.Name}} · {{.Indicator.Name}}"
              />
            </el-form-item>
            <el-form-item label="Body template">
              <el-input
                v-model="form.notify_body_tpl"
                type="textarea"
                :rows="6"
                placeholder="**Rule**: {{.Rule.Name}}&#10;**Value**: {{.Value}}&#10;**At**: {{.Time}}"
              />
            </el-form-item>
            <el-form-item label=" ">
              <div class="tpl-help">
                <div>Leave both blank to use the built-in template. Go <code>text/template</code> syntax.</div>
                <div class="tpl-vars">
                  Variables: <code>.Severity</code>, <code>.Rule.{ID,Name,IndicatorKey}</code>,
                  <code>.Collector.{ID,Name}</code>, <code>.Site.{ID,Name,BaseURL,Tags}</code>,
                  <code>.Indicator.{ID,Key,Name,Type,Unit}</code>, <code>.Value</code>,
                  <code>.ValueRaw</code>, <code>.ValueNum</code>, <code>.RunID</code>, <code>.Time</code>.
                  Functions: <code>upper lower printf default now</code>.
                </div>
                <div class="tpl-actions">
                  <el-radio-group v-model="previewSeverity" size="small">
                    <el-radio-button value="alert">alert</el-radio-button>
                    <el-radio-button value="recovery">recovery</el-radio-button>
                  </el-radio-group>
                  <el-button size="small" :loading="previewLoading" @click="previewNotify">Preview</el-button>
                </div>
              </div>
            </el-form-item>
          </el-collapse-item>
        </el-collapse>

        <el-form-item label="Target">
          <el-radio-group v-model="form.target_type">
            <el-radio value="all">All sites</el-radio>
            <el-radio value="tags">Sites with tag(s)</el-radio>
            <el-radio value="indicator">Specific indicator</el-radio>
          </el-radio-group>
        </el-form-item>

        <el-form-item v-if="form.target_type === 'indicator'" label="Indicator">
          <el-select
            v-model="form.target_indicator_id"
            filterable
            placeholder="Select a numeric indicator"
            style="width: 100%"
            @change="onIndicatorSelect"
          >
            <el-option
              v-for="opt in selectableIndicators"
              :key="opt.id"
              :value="opt.id"
              :label="opt.label"
            />
          </el-select>
          <div class="form-hint" style="margin-left: 0; margin-top: 4px">
            Enabled indicator-specific rules override global and tag rules for that indicator.
          </div>
        </el-form-item>

        <el-form-item v-if="form.target_type === 'tags'" label="Tags">
          <div class="tag-editor">
            <el-tag
              v-for="t in form.target_tags"
              :key="t"
              closable
              size="small"
              effect="plain"
              @close="removeTag(t)"
            >{{ t }}</el-tag>
            <el-input
              v-if="tagInputVisible"
              ref="tagInputRef"
              v-model="tagInput"
              size="small"
              class="tag-editor-input"
              @keydown="onTagInputKey"
              @keydown.enter.prevent="commitTagInput"
              @blur="commitTagInput"
            />
            <el-button v-else size="small" plain @click="showTagInput">+ Tag</el-button>
          </div>
          <div v-if="suggestedTagsRemaining.length" class="tag-hints">
            <span class="form-hint">Existing site tags:</span>
            <el-tag
              v-for="t in suggestedTagsRemaining"
              :key="t"
              size="small"
              effect="plain"
              class="tag-hint-item"
              @click="pickSuggestedTag(t)"
            >+ {{ t }}</el-tag>
          </div>
        </el-form-item>

        <el-form-item v-if="form.target_type !== 'indicator'" label="Exclude tags">
          <div class="tag-editor">
            <el-tag
              v-for="t in form.exclude_tags"
              :key="t"
              closable
              size="small"
              effect="plain"
              type="info"
              @close="removeExTag(t)"
            >{{ t }}</el-tag>
            <el-input
              v-if="exTagInputVisible"
              ref="exTagInputRef"
              v-model="exTagInput"
              size="small"
              class="tag-editor-input"
              @keydown="onExTagInputKey"
              @keydown.enter.prevent="commitExTagInput"
              @blur="commitExTagInput"
            />
            <el-button v-else size="small" plain @click="showExTagInput">+ Tag</el-button>
          </div>
          <div class="form-hint" style="margin-left: 0; margin-top: 4px">
            Sites carrying any of these tags are skipped, even when targeted above.
          </div>
          <div v-if="suggestedExTagsRemaining.length" class="tag-hints">
            <span class="form-hint">Existing site tags:</span>
            <el-tag
              v-for="t in suggestedExTagsRemaining"
              :key="t"
              size="small"
              effect="plain"
              class="tag-hint-item"
              @click="pickSuggestedExTag(t)"
            >+ {{ t }}</el-tag>
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialog = false">Cancel</el-button>
        <el-button type="primary" @click="save">Save</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="previewDialog" title="Notification preview" width="600px">
      <div v-if="previewResult" class="preview-block">
        <div class="preview-row">
          <div class="preview-label">Severity</div>
          <el-tag size="small" effect="plain" :type="previewResult.severity === 'recovery' ? 'success' : 'warning'">
            {{ previewResult.severity }}
          </el-tag>
        </div>
        <div class="preview-row">
          <div class="preview-label">Title</div>
          <div class="preview-value">{{ previewResult.title }}</div>
        </div>
        <div v-if="previewResult.title_err" class="preview-error">title error: {{ previewResult.title_err }}</div>
        <div class="preview-row preview-row-stack">
          <div class="preview-label">Body</div>
          <pre class="preview-value preview-body">{{ previewResult.body }}</pre>
        </div>
        <div v-if="previewResult.body_err" class="preview-error">body error: {{ previewResult.body_err }}</div>
        <div v-if="!previewResult.title_err && !previewResult.body_err" class="form-hint" style="margin-top: 8px; margin-left: 0">
          Rendered against a sample context (Site=example.com, Indicator=Balance, Value=12.34 CNY).
        </div>
      </div>
      <template #footer>
        <el-button type="primary" @click="previewDialog = false">Close</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.subtitle {
  color: var(--sg-text-secondary);
  font-size: 13px;
  margin-top: 4px;
}
.rule-disabled {
  color: var(--sg-text-muted);
  text-decoration: line-through;
}
.tag-cell-item {
  margin-right: 4px;
}
.target-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.target-excl {
  font-size: 12px;
}
.target-indicator {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  max-width: 100%;
}
.target-indicator-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.tag-cell-empty {
  color: var(--sg-text-muted);
}
.cond-row {
  display: flex;
  gap: 8px;
  align-items: center;
  flex-wrap: wrap;
}
.cond-row .lhs {
  color: var(--sg-text-secondary);
}
.tag-editor {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  align-items: center;
}
.tag-editor-input {
  width: 120px;
}
.tag-hints {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 8px;
  align-items: center;
}
.tag-hint-item {
  cursor: pointer;
}
.form-hint {
  font-size: 12px;
  color: var(--sg-text-secondary);
  margin-left: 8px;
}
.tpl-collapse {
  margin-bottom: 18px;
  border-top: 1px solid var(--sg-border-soft);
  border-bottom: 1px solid var(--sg-border-soft);
}
.tpl-collapse-title {
  font-size: 13px;
  color: var(--sg-text-secondary);
}
.tpl-help {
  font-size: 12px;
  color: var(--sg-text-secondary);
  line-height: 1.6;
  width: 100%;
}
.tpl-help code {
  background: var(--sg-aside-hover-bg);
  padding: 1px 4px;
  border-radius: 4px;
  font-size: 11px;
}
.tpl-vars {
  margin-top: 4px;
}
.tpl-actions {
  display: flex;
  gap: 8px;
  align-items: center;
  margin-top: 8px;
}
.preview-block {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.preview-row {
  display: flex;
  gap: 12px;
  align-items: baseline;
}
.preview-row-stack {
  flex-direction: column;
  align-items: flex-start;
  gap: 6px;
}
.preview-label {
  width: 64px;
  flex-shrink: 0;
  color: var(--sg-text-secondary);
  font-size: 12px;
}
.preview-value {
  color: var(--sg-text-primary);
  word-break: break-word;
  white-space: pre-wrap;
}
.preview-body {
  background: var(--sg-aside-hover-bg);
  padding: 10px 12px;
  border-radius: 6px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  line-height: 1.5;
  width: 100%;
  margin: 0;
  max-height: 320px;
  overflow: auto;
}
.preview-error {
  color: var(--el-color-danger);
  font-size: 12px;
}
</style>
