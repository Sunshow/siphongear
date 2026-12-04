<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '@/api'
import {
  OP_OPTIONS,
  evaluateCompare,
  formatRuleCondition,
  formatRuleTargetScope,
  getCardRules,
  opLabel,
  type CompareOp,
  type DashboardCard,
  type NotifyChannelOption,
  type RuleRow
} from '@/utils/rules'

const props = defineProps<{
  modelValue: boolean
  card: DashboardCard | null
  allRules: RuleRow[]
  channels: NotifyChannelOption[]
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', v: boolean): void
  (e: 'saved'): void
}>()

const router = useRouter()
const saving = ref(false)
const deleting = ref(false)
const showAdvanced = ref(false)
const creatingNew = ref(false)
const selectedRuleId = ref<number>(0)
const valueInputRef = ref<any>(null)

const form = reactive({
  id: 0,
  name: '',
  enabled: true,
  priority: 50,
  cond_op: 'lt' as CompareOp,
  cond_value: 0,
  notify_channel_ids: [] as number[],
  notify_title_tpl: '',
  notify_body_tpl: '',
  extra_conditions: [] as any[],
  actions: [{ type: 'indicator_color' }] as any[]
})

const visible = computed({
  get: () => props.modelValue,
  set: (v: boolean) => emit('update:modelValue', v)
})

const cardRules = computed(() => {
  if (!props.card) {
    return { dedicated: [], enabledDedicated: [], inherited: [], overridden: false, active: [] }
  }
  return getCardRules(props.card, props.allRules)
})

const dedicatedRules = computed(() => cardRules.value.dedicated)
const inheritedRules = computed(() => cardRules.value.inherited)

const otherEnabledDedicatedCount = computed(() =>
  dedicatedRules.value.filter(r => r.enabled && r.id !== form.id).length
)

const willOverrideInherited = computed(() =>
  form.enabled || otherEnabledDedicatedCount.value > 0
)

const defaultRuleName = computed(() => {
  if (!props.card) return ''
  const site = props.card.site_name || `Site #${props.card.site_id}`
  const ind = props.card.name || props.card.key
  const v = form.cond_value === null || form.cond_value === undefined ? '' : ` ${form.cond_value}`
  return `${site} · ${ind} ${opLabel(form.cond_op)}${v}`
})

const hasCustomTemplates = computed(() =>
  Boolean(form.notify_title_tpl.trim() || form.notify_body_tpl.trim())
)

const formattedCurrentValue = computed(() => {
  const c = props.card
  if (!c || c.value_num === null || c.value_num === undefined) return '—'
  const n = c.value_num
  const s = Number.isInteger(n)
    ? String(n)
    : n.toFixed(Math.min(4, Math.max(0, 6 - String(Math.trunc(n)).length)))
  return c.unit ? `${s} ${c.unit}` : s
})

const livePreview = computed(() => {
  const c = props.card
  if (!c) return null
  if (!form.enabled) {
    return { state: 'paused' as const, text: 'Rule is paused' }
  }
  if (c.value_num === null || c.value_num === undefined) {
    return { state: 'nodata' as const, text: 'No numeric data yet — will evaluate after next run' }
  }
  if (form.cond_value === null || form.cond_value === undefined) return null
  const threshold = Number(form.cond_value)
  if (Number.isNaN(threshold)) return null
  const matched = evaluateCompare(form.cond_op, c.value_num, threshold)
  const valStr = formattedCurrentValue.value
  const unitSuffix = c.unit ? ` ${c.unit}` : ''
  if (matched) {
    return {
      state: 'alert' as const,
      text: `Triggers now (${valStr} ${opLabel(form.cond_op)} ${threshold}${unitSuffix})`
    }
  }
  return {
    state: 'ok' as const,
    text: `Currently OK (${valStr} is not ${opLabel(form.cond_op)} ${threshold}${unitSuffix})`
  }
})

function loadRuleIntoForm(r: RuleRow) {
  const c = r.conditions?.[0]
  selectedRuleId.value = r.id
  creatingNew.value = false
  Object.assign(form, {
    id: r.id,
    name: r.name,
    enabled: r.enabled,
    priority: r.priority,
    cond_op: (c?.op || 'lt') as CompareOp,
    cond_value: c?.value ?? 0,
    notify_channel_ids: [...(r.notify_channel_ids_arr || [])],
    notify_title_tpl: r.notify_title_tpl || '',
    notify_body_tpl: r.notify_body_tpl || '',
    extra_conditions: (r.conditions || []).slice(1),
    actions: r.actions?.length ? [...r.actions] : [{ type: 'indicator_color' }]
  })
}

function resetCreateForm() {
  selectedRuleId.value = 0
  creatingNew.value = true
  Object.assign(form, {
    id: 0,
    name: '',
    enabled: true,
    priority: 50,
    cond_op: 'lt' as CompareOp,
    cond_value: 0,
    notify_channel_ids: [],
    notify_title_tpl: '',
    notify_body_tpl: '',
    extra_conditions: [],
    actions: [{ type: 'indicator_color' }]
  })
}

function initDialog() {
  showAdvanced.value = false
  if (dedicatedRules.value.length > 0) {
    // Prefer the currently matched dedicated rule, else first enabled, else first
    const matchedId = props.card?.matched_rule?.id
    const preferred =
      dedicatedRules.value.find(r => r.id === matchedId) ||
      dedicatedRules.value.find(r => r.enabled) ||
      dedicatedRules.value[0]
    loadRuleIntoForm(preferred)
  } else {
    resetCreateForm()
  }
  nextTick(() => {
    const el = valueInputRef.value?.$el?.querySelector?.('input')
    if (el) {
      el.focus()
      el.select?.()
    }
  })
}

watch(
  [() => props.modelValue, () => props.card?.indicator_id],
  ([open, id], [prevOpen, prevId]) => {
    if (open && props.card && (!prevOpen || id !== prevId)) {
      initDialog()
    }
  }
)

function startAddAnother() {
  resetCreateForm()
  nextTick(() => {
    const el = valueInputRef.value?.$el?.querySelector?.('input')
    if (el) {
      el.focus()
      el.select?.()
    }
  })
}

function cancelAddAnother() {
  if (dedicatedRules.value.length > 0) {
    loadRuleIntoForm(dedicatedRules.value[0])
  }
}

async function save() {
  if (!props.card) return
  if (form.cond_value === null || form.cond_value === undefined || Number.isNaN(Number(form.cond_value))) {
    ElMessage.error('Please enter a valid threshold value')
    return
  }
  const numVal = Number(form.cond_value)
  const finalName = form.name.trim() || defaultRuleName.value
  const conditions = [
    { type: 'compare', op: form.cond_op, value: numVal },
    ...form.extra_conditions
  ]
  const body = {
    name: finalName,
    enabled: form.enabled,
    priority: Number(form.priority) || 0,
    indicator_key: props.card.key,
    target_type: 'indicator',
    target_indicator_id: props.card.indicator_id,
    target_tags: [],
    exclude_tags: [],
    conditions,
    actions: form.actions.length ? form.actions : [{ type: 'indicator_color' }],
    notify_channel_ids: form.notify_channel_ids,
    notify_title_tpl: form.notify_title_tpl,
    notify_body_tpl: form.notify_body_tpl
  }
  saving.value = true
  try {
    if (form.id) {
      await api.rules.update(form.id, body)
      ElMessage.success('Alert rule updated')
    } else {
      await api.rules.create(body)
      ElMessage.success('Alert rule saved')
    }
    emit('saved')
    visible.value = false
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Save failed')
  } finally {
    saving.value = false
  }
}

async function removeCurrent() {
  if (!form.id) return
  try {
    await ElMessageBox.confirm(`Delete alert rule "${form.name}"?`, 'Confirm', {
      type: 'warning',
      confirmButtonText: 'Delete',
      cancelButtonText: 'Cancel'
    })
  } catch {
    return
  }
  deleting.value = true
  try {
    await api.rules.remove(form.id)
    ElMessage.success('Alert rule deleted')
    emit('saved')
    visible.value = false
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Delete failed')
  } finally {
    deleting.value = false
  }
}

function gotoRules() {
  visible.value = false
  router.push({ name: 'rules' })
}

function gotoNotifications() {
  visible.value = false
  router.push({ name: 'notifications' })
}
</script>

<template>
  <el-dialog
    v-model="visible"
    :title="form.id ? 'Alert Rule' : 'Set Alert Rule'"
    width="520px"
    destroy-on-close
  >
    <div v-if="card" class="quick-rule-body">
      <div class="card-context">
        <div class="context-left">
          <div class="context-title">
            <span class="context-site">{{ card.site_name || `Site #${card.site_id}` }}</span>
            <span class="context-sep">·</span>
            <span class="context-ind">{{ card.name || card.key }}</span>
          </div>
          <div class="context-meta">
            <span class="context-key">{{ card.key }}</span>
            <template v-if="card.collector_name && card.collector_name !== card.site_name">
              <span class="context-sep">·</span>
              <span>{{ card.collector_name }}</span>
            </template>
          </div>
        </div>
        <div class="context-right">
          <div class="context-val-lbl">Current</div>
          <div class="context-val" :class="{ 'is-warning': !!card.matched_rule }">
            {{ formattedCurrentValue }}
          </div>
        </div>
      </div>

      <div v-if="dedicatedRules.length > 1 || (dedicatedRules.length >= 1 && creatingNew)" class="rule-tabs">
        <button
          v-for="r in dedicatedRules"
          :key="r.id"
          type="button"
          class="rule-tab"
          :class="{ active: !creatingNew && selectedRuleId === r.id, disabled: !r.enabled }"
          @click="loadRuleIntoForm(r)"
        >
          <span class="tab-dot" :class="{ on: r.enabled }"></span>
          <span>{{ formatRuleCondition(r) }}</span>
        </button>
        <button
          type="button"
          class="rule-tab rule-tab-add"
          :class="{ active: creatingNew }"
          @click="startAddAnother"
        >+ New</button>
      </div>

      <el-form label-width="88px" class="quick-form" @submit.prevent="save">
        <el-form-item label="Condition">
          <div class="cond-row">
            <span class="lhs">value</span>
            <el-select v-model="form.cond_op" style="width: 82px">
              <el-option
                v-for="op in OP_OPTIONS"
                :key="op.value"
                :value="op.value"
                :label="op.label"
              />
            </el-select>
            <el-input-number
              ref="valueInputRef"
              v-model="form.cond_value"
              :step="1"
              controls-position="right"
              class="val-input"
              @keydown.enter.prevent="save"
            />
            <span v-if="card.unit" class="cond-unit">{{ card.unit }}</span>
          </div>
          <div v-if="livePreview" class="live-preview" :class="`is-${livePreview.state}`">
            {{ livePreview.text }}
          </div>
        </el-form-item>

        <el-form-item label="Notify">
          <template v-if="channels.length">
            <el-select
              v-model="form.notify_channel_ids"
              multiple
              collapse-tags
              collapse-tags-tooltip
              placeholder="Visual highlight only (optional)"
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
            <div class="field-hint">
              Fires only on OK→alert and alert→OK transitions.
            </div>
          </template>
          <div v-else class="field-hint" style="margin-top: 0">
            No notification channels yet.
            <el-button link type="primary" size="small" @click="gotoNotifications">Configure channels</el-button>
          </div>
        </el-form-item>

        <el-form-item label="Enabled">
          <div class="enabled-row">
            <el-switch v-model="form.enabled" />
            <span v-if="inheritedRules.length" class="field-hint" style="margin-top: 0">
              <template v-if="willOverrideInherited">
                Overrides global/tag rule(s) for this card
              </template>
              <template v-else>
                Paused — global/tag rule(s) apply while off
              </template>
            </span>
          </div>
        </el-form-item>

        <div class="advanced-toggle">
          <el-button link size="small" @click="showAdvanced = !showAdvanced">
            {{ showAdvanced ? 'Hide options' : 'More options (name, priority)' }}
          </el-button>
        </div>

        <template v-if="showAdvanced">
          <el-form-item label="Name">
            <el-input
              v-model="form.name"
              :placeholder="defaultRuleName"
              @keydown.enter.prevent="save"
            />
          </el-form-item>
          <el-form-item label="Priority">
            <div class="prio-row">
              <el-input-number v-model="form.priority" :min="0" :max="9999" :step="10" />
              <span class="field-hint" style="margin-top: 0">Smaller evaluated first (default 50).</span>
            </div>
          </el-form-item>
          <el-form-item v-if="hasCustomTemplates" label="Template">
            <div class="field-hint" style="margin-top: 0">
              Custom notification template is preserved.
              <el-button link type="primary" size="small" @click="gotoRules">Edit in Rules</el-button>
            </div>
          </el-form-item>
        </template>
      </el-form>

      <div v-if="inheritedRules.length" class="inherited-box">
        <div class="inherited-head">
          <span class="inherited-title">
            {{ willOverrideInherited ? 'Overridden global / tag rules' : 'Active global / tag rules' }}
          </span>
          <el-button link type="primary" size="small" @click="gotoRules">Manage in Rules</el-button>
        </div>
        <div v-for="r in inheritedRules" :key="r.id" class="inherited-item" :class="{ overridden: willOverrideInherited }">
          <span class="inherited-cond">{{ formatRuleCondition(r) }}</span>
          <span class="inherited-name">{{ r.name }}</span>
          <span class="inherited-scope">{{ formatRuleTargetScope(r) }}</span>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="dialog-footer">
        <div class="footer-left">
          <el-button
            v-if="form.id"
            type="danger"
            link
            :loading="deleting"
            @click="removeCurrent"
          >Delete</el-button>
          <el-button
            v-if="form.id && dedicatedRules.length === 1"
            link
            size="small"
            @click="startAddAnother"
          >+ Add another</el-button>
          <el-button
            v-if="creatingNew && dedicatedRules.length > 0"
            link
            size="small"
            @click="cancelAddAnother"
          >Back</el-button>
        </div>
        <div class="footer-right">
          <el-button @click="visible = false">Cancel</el-button>
          <el-button type="primary" :loading="saving" @click="save">Save</el-button>
        </div>
      </div>
    </template>
  </el-dialog>
</template>

<style scoped>
.quick-rule-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.card-context {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  padding: 10px 12px;
  border-radius: 8px;
  background: var(--sg-aside-hover-bg);
  border: 1px solid var(--sg-border-soft);
}
.context-left {
  min-width: 0;
  flex: 1;
}
.context-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 14px;
  font-weight: 600;
  color: var(--sg-text-primary);
  flex-wrap: wrap;
}
.context-sep {
  color: var(--sg-text-muted);
}
.context-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 4px;
  font-size: 12px;
  color: var(--sg-text-secondary);
}
.context-key {
  font-family: ui-monospace, "SF Mono", Menlo, monospace;
  background: var(--sg-bg-card);
  border: 1px solid var(--sg-border-soft);
  padding: 0 5px;
  border-radius: 4px;
  color: var(--sg-text-primary);
}
.context-right {
  text-align: right;
  flex-shrink: 0;
}
.context-val-lbl {
  font-size: 11px;
  color: var(--sg-text-muted);
}
.context-val {
  font-size: 16px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: var(--sg-text-primary);
}
.context-val.is-warning {
  color: var(--el-color-danger);
}

.rule-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  align-items: center;
}
.rule-tab {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid var(--sg-border);
  background: var(--sg-bg-card);
  color: var(--sg-text-secondary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: all .15s;
}
.rule-tab:hover {
  border-color: var(--ep-color-primary-light-5);
  color: var(--sg-text-primary);
}
.rule-tab.active {
  border-color: var(--ep-color-primary);
  background: var(--ep-color-primary-light-9);
  color: var(--ep-color-primary);
}
.rule-tab.disabled {
  opacity: 0.7;
  border-style: dashed;
}
.rule-tab-add {
  border-style: dashed;
}
.tab-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--sg-text-muted);
}
.tab-dot.on {
  background: var(--el-color-success);
}

.quick-form :deep(.el-form-item) {
  margin-bottom: 14px;
}
.cond-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  width: 100%;
}
.cond-row .lhs {
  color: var(--sg-text-secondary);
  font-size: 13px;
}
.val-input {
  width: 160px;
}
.cond-unit {
  font-size: 12px;
  color: var(--sg-text-secondary);
}

.live-preview {
  width: 100%;
  margin-top: 6px;
  font-size: 12px;
  line-height: 1.4;
}
.live-preview.is-alert {
  color: var(--el-color-danger);
  font-weight: 500;
}
.live-preview.is-ok {
  color: var(--el-color-success);
}
.live-preview.is-paused,
.live-preview.is-nodata {
  color: var(--sg-text-muted);
}

.enabled-row,
.prio-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.field-hint {
  font-size: 12px;
  color: var(--sg-text-secondary);
  line-height: 1.5;
  margin-top: 4px;
}

.advanced-toggle {
  margin: -6px 0 8px 88px;
}

.inherited-box {
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px dashed var(--sg-border);
  background: var(--sg-bg-page);
  font-size: 12px;
}
.inherited-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 6px;
}
.inherited-title {
  font-weight: 600;
  color: var(--sg-text-secondary);
}
.inherited-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 3px 0;
  color: var(--sg-text-primary);
  flex-wrap: wrap;
}
.inherited-item.overridden {
  color: var(--sg-text-muted);
  text-decoration: line-through;
}
.inherited-cond {
  font-family: ui-monospace, "SF Mono", Menlo, monospace;
  background: var(--sg-aside-hover-bg);
  padding: 1px 6px;
  border-radius: 4px;
}
.inherited-name {
  font-weight: 500;
}
.inherited-scope {
  color: var(--sg-text-muted);
}

.dialog-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
}
.footer-left,
.footer-right {
  display: flex;
  align-items: center;
  gap: 6px;
}

@media (max-width: 768px) {
  .advanced-toggle {
    margin-left: 0;
  }
}
</style>
