<template>
  <div class="space-y-1.5">
    <div class="flex items-center gap-1.5">
      <select :value="presetValue" class="min-w-0 flex-1" @change="onPresetChange">
        <option v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</option>
        <option value="custom">自定义…</option>
      </select>
      <div v-if="customizing" class="flex shrink-0 items-center gap-1">
        <input
          v-model.number="customValue"
          type="number"
          min="1"
          max="44640"
          class="w-16"
          aria-label="过期提醒间隔"
          @change="applyCustom"
          @keydown.enter.prevent="applyCustom"
        />
        <select v-model="customUnit" @change="applyCustom">
          <option :value="1">分钟</option>
          <option :value="60">小时</option>
          <option :value="1440">天</option>
        </select>
      </div>
    </div>
    <div v-if="modelValue > 0" class="flex items-center gap-1.5">
      <select :value="countValue" class="min-w-0 flex-1" @change="onCountChange">
        <option v-for="option in countOptions" :key="option.value" :value="option.value">{{ option.label }}</option>
        <option value="custom">自定义次数…</option>
      </select>
      <template v-if="countCustomizing">
        <input
          v-model.number="customCount"
          type="number"
          min="1"
          max="1000"
          class="w-16"
          aria-label="过期提醒次数"
          @change="applyCount"
          @keydown.enter.prevent="applyCount"
        />
        <span class="shrink-0 text-[11px] font-semibold text-muted-foreground">次</span>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'

const props = defineProps<{
  /** 过期提醒间隔（分钟），0 表示不提醒 */
  modelValue: number
  /** 过期提醒最多催办几次，0 表示不限（直到完成 / 编辑 / 删除） */
  countValue?: number
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: number): void
  (e: 'update:countValue', value: number): void
}>()

const options = [
  { value: 0, label: '不过期提醒' },
  { value: 5, label: '每 5 分钟' },
  { value: 15, label: '每 15 分钟' },
  { value: 30, label: '每 30 分钟' },
  { value: 60, label: '每 1 小时' },
  { value: 120, label: '每 2 小时' },
  { value: 240, label: '每 4 小时' },
  { value: 1440, label: '每 1 天' },
]

const customizing = ref(false)
const customValue = ref(30)
const customUnit = ref(60)
const MAX_MINUTES = 60 * 24 * 31

const countOptions = [
  { value: 0, label: '催到完成为止' },
  { value: 1, label: '只再提醒 1 次' },
  { value: 2, label: '最多提醒 2 次' },
  { value: 3, label: '最多提醒 3 次' },
  { value: 5, label: '最多提醒 5 次' },
]
const countCustomizing = ref(false)
const customCount = ref(4)
const countValue = computed(() => {
  if (countCustomizing.value) return 'custom'
  const count = props.countValue || 0
  return countOptions.some(option => option.value === count) ? count : 'custom'
})

const presetValue = computed(() => {
  if (customizing.value) return 'custom'
  return options.some(o => o.value === props.modelValue) ? props.modelValue : 'custom'
})

watch(() => props.modelValue, value => {
  if (value !== 0 && !options.some(o => o.value === value)) {
    // 服务端返回了自定义间隔：展开编辑框并换算默认单位
    enterCustom(value)
  } else if (value === 0) {
    customizing.value = false
  }
}, { immediate: true })

watch(() => props.countValue, value => {
  const count = value || 0
  if (count > 0 && !countOptions.some(option => option.value === count)) {
    countCustomizing.value = true
    customCount.value = count
  } else if (count === 0) {
    countCustomizing.value = false
  }
}, { immediate: true })

function onCountChange(event: Event) {
  const raw = (event.target as HTMLSelectElement).value
  if (raw === 'custom') {
    countCustomizing.value = true
    customCount.value = (props.countValue || 0) > 0 ? Number(props.countValue) : 4
    applyCount()
    return
  }
  countCustomizing.value = false
  emit('update:countValue', Number(raw))
}

function applyCount() {
  const value = Math.round(customCount.value || 0)
  const clamped = Math.max(1, Math.min(1000, value))
  customCount.value = clamped
  emit('update:countValue', clamped)
}

function onPresetChange(event: Event) {
  const raw = (event.target as HTMLSelectElement).value
  if (raw === 'custom') {
    enterCustom(props.modelValue || 60)
    applyCustom()
    return
  }
  customizing.value = false
  emit('update:modelValue', Number(raw))
}

function enterCustom(minutes: number) {
  customizing.value = true
  if (minutes > 0 && minutes % 1440 === 0) {
    customValue.value = minutes / 1440
    customUnit.value = 1440
  } else if (minutes > 0 && minutes % 60 === 0) {
    customValue.value = minutes / 60
    customUnit.value = 60
  } else if (minutes > 0) {
    customValue.value = minutes
    customUnit.value = 1
  }
}

function applyCustom() {
  const minutes = Math.round((customValue.value || 0) * customUnit.value)
  emit('update:modelValue', Math.max(0, Math.min(MAX_MINUTES, minutes)))
}
</script>

<style scoped>
select { @apply h-9 w-full rounded-xl border border-border bg-surface px-3 text-base font-medium text-foreground outline-none focus:border-brand-500/50 sm:text-xs; }
input { @apply h-9 rounded-xl border border-border bg-surface px-2 text-base font-medium text-foreground outline-none focus:border-brand-500/50 sm:text-xs; }
</style>
