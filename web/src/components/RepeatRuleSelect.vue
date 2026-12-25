<template>
  <div class="space-y-1.5">
    <div class="flex items-center gap-1.5">
      <select :value="rule" class="min-w-0 flex-1" @change="onRuleChange">
        <option value="none">不重复</option>
        <option value="daily">每天</option>
        <option value="weekly">每周</option>
        <option value="monthly">每月</option>
        <option value="yearly">每年</option>
      </select>
      <template v-if="rule !== 'none'">
        <span class="shrink-0 text-[11px] font-semibold text-muted-foreground">每</span>
        <input
          v-model.number="intervalValue"
          type="number"
          min="1"
          max="365"
          class="w-14"
          aria-label="循环间隔"
          @change="applyInterval"
          @keydown.enter.prevent="applyInterval"
        />
        <span class="shrink-0 text-[11px] font-semibold text-muted-foreground">{{ unitLabel }}</span>
      </template>
    </div>

    <div v-if="rule !== 'none'" class="flex items-center gap-1.5">
      <select :value="countPreset" class="min-w-0 flex-1" @change="onCountChange">
        <option v-for="option in countOptions" :key="option.value" :value="option.value">{{ option.label }}</option>
        <option value="custom">自定义次数…</option>
      </select>
      <template v-if="customizing">
        <input
          v-model.number="customCount"
          type="number"
          min="1"
          max="1000"
          class="w-16"
          aria-label="循环次数"
          @change="applyCount"
          @keydown.enter.prevent="applyCount"
        />
        <span class="shrink-0 text-[11px] font-semibold text-muted-foreground">次</span>
      </template>
    </div>

    <p v-if="rule !== 'none' && count > 0" class="text-[10px] leading-4 text-muted-foreground">
      {{ summary }}
    </p>
  </div>
</template>

<script setup lang="ts">
// 循环频率设置：重复单位（每天 / 每周 / 每月 / 每年）× 间隔 × 总次数。
//
// 后端把这三件事拆成 repeat_rule + repeat_interval + repeat_count 三个字段，
// 这里负责把它们组合成「每 3 天，共 5 次」这种用户能直接读懂的设置。
// 间隔与次数都只在有循环规则时才出现，避免「不重复」还挂着一串没意义的输入框。
import { computed, ref, watch } from 'vue'

const props = withDefaults(defineProps<{
  /** 重复规则：none / daily / weekly / monthly / yearly */
  rule: string
  /** 间隔倍数，1 表示每个周期一次 */
  interval?: number
  /** 总次数上限，0 表示不限 */
  count?: number
  /** 已完成的次数，用于显示进度 */
  done?: number
}>(), { interval: 1, count: 0, done: 0 })

const emit = defineEmits<{
  (e: 'update:rule', value: string): void
  (e: 'update:interval', value: number): void
  (e: 'update:count', value: number): void
}>()

const countOptions = [
  { value: 0, label: '不限次数' },
  { value: 3, label: '共 3 次' },
  { value: 5, label: '共 5 次' },
  { value: 10, label: '共 10 次' },
  { value: 20, label: '共 20 次' },
]

const intervalValue = ref(props.interval > 0 ? props.interval : 1)
const customizing = ref(false)
const customCount = ref(6)
const MAX_COUNT = 1000

const unitLabel = computed(() => ({ daily: '天', weekly: '周', monthly: '个月', yearly: '年' } as Record<string, string>)[props.rule] || '天')
const ruleText = computed(() => ({ daily: '天', weekly: '周', monthly: '个月', yearly: '年' } as Record<string, string>)[props.rule] || '天')

const countPreset = computed(() => {
  if (customizing.value) return 'custom'
  return countOptions.some(option => option.value === props.count) ? props.count : 'custom'
})

const summary = computed(() => {
  const every = props.interval > 1 ? `每 ${props.interval} ${ruleText.value}` : `每${ruleText.value}`
  const total = props.count > 0 ? `，共 ${props.count} 次` : ''
  const progress = props.count > 0 && props.done > 0 ? `（已完成 ${Math.min(props.done, props.count)} 次）` : ''
  return `${every}${total}${progress}`
})

watch(() => props.interval, value => {
  intervalValue.value = value > 0 ? value : 1
})

watch(() => props.count, value => {
  if (value > 0 && !countOptions.some(option => option.value === value)) {
    customizing.value = true
    customCount.value = value
  } else if (value === 0) {
    customizing.value = false
  }
}, { immediate: true })

function onRuleChange(event: Event) {
  const rule = (event.target as HTMLSelectElement).value
  emit('update:rule', rule)
  if (rule === 'none') {
    customizing.value = false
    emit('update:interval', 1)
    emit('update:count', 0)
    return
  }
  if (!(props.interval > 0)) emit('update:interval', 1)
}

function applyInterval() {
  const value = Math.round(intervalValue.value || 1)
  const clamped = Math.max(1, Math.min(365, value))
  intervalValue.value = clamped
  emit('update:interval', clamped)
}

function onCountChange(event: Event) {
  const raw = (event.target as HTMLSelectElement).value
  if (raw === 'custom') {
    customizing.value = true
    customCount.value = props.count > 0 ? props.count : 6
    applyCount()
    return
  }
  customizing.value = false
  emit('update:count', Number(raw))
}

function applyCount() {
  const value = Math.round(customCount.value || 0)
  const clamped = Math.max(1, Math.min(MAX_COUNT, value))
  customCount.value = clamped
  emit('update:count', clamped)
}
</script>

<style scoped>
select { @apply h-9 w-full rounded-xl border border-border bg-surface px-2 text-base font-medium text-foreground outline-none focus:border-brand-500/50 sm:text-xs; }
input { @apply h-9 rounded-xl border border-border bg-surface px-2 text-base font-medium text-foreground outline-none focus:border-brand-500/50 sm:text-xs; }
</style>
