import assert from 'node:assert/strict'
import { beforeEach, describe, it } from 'node:test'
import {
  SUPPORT_KEYS,
  markAutoPromptVersion,
  markBannerDismissed,
  markSupported,
  migrateSupportStorage,
  shouldAutoPrompt,
  shouldShowBanner,
  type SupportStorage,
} from '../src/stores/support-storage.ts'

class MemoryStorage implements SupportStorage {
  private data = new Map<string, string>()
  getItem(key: string) { return this.data.get(key) ?? null }
  setItem(key: string, value: string) { this.data.set(key, value) }
  removeItem(key: string) { this.data.delete(key) }
}

describe('reminders 支持状态存储', () => {
  let storage: MemoryStorage

  beforeEach(() => {
    storage = new MemoryStorage()
  })

  it('新用户按版本自动提示，同版本只提示一次', () => {
    const state = migrateSupportStorage(storage)
    assert.equal(shouldAutoPrompt(state, 'v1'), true)
    markAutoPromptVersion(storage, 'v1')
    const next = migrateSupportStorage(storage)
    assert.equal(storage.getItem(SUPPORT_KEYS.autoPromptVersion), 'v1')
    assert.equal(storage.getItem('donate_auto_prompt_version'), null)
    assert.equal(shouldAutoPrompt(next, 'v1'), false)
    assert.equal(shouldAutoPrompt(next, 'v2'), true)
  })

  it('暂不支持或关闭只抑制当前版本', () => {
    markAutoPromptVersion(storage, 'v1')
    const state = migrateSupportStorage(storage)
    assert.equal(shouldAutoPrompt(state, 'v1'), false)
    assert.equal(shouldAutoPrompt(state, 'v2'), true)
    assert.equal(state.supportedForever, false)
  })

  it('已支持意图永久停止自动提示', () => {
    markSupported(storage, 'v1')
    const state = migrateSupportStorage(storage)
    assert.equal(state.supportedForever, true)
    assert.equal(shouldAutoPrompt(state, 'v1'), false)
    assert.equal(shouldAutoPrompt(state, 'v2'), false)
  })

  it('迁移本应用旧前缀支持版本', () => {
    storage.setItem('reminders.donate_supported_version', 'v1')
    const state = migrateSupportStorage(storage)
    assert.equal(state.supportedVersion, 'v1')
    assert.equal(state.supportedForever, true)
    assert.equal(storage.getItem(SUPPORT_KEYS.supportedForever), '1')
  })

  it('裸 donate_supported_version 不信任、不删除', () => {
    storage.setItem('donate_supported_version', 'other-app')
    const state = migrateSupportStorage(storage)
    assert.equal(state.supportedVersion, '')
    assert.equal(state.supportedForever, false)
    assert.equal(shouldAutoPrompt(state, 'v1'), true)
    assert.equal(storage.getItem('donate_supported_version'), 'other-app')
  })

  it('含糊旧前缀键在无支持记录时清理，裸键保持不变', () => {
    storage.setItem('reminders.donate_prompt_seen', '1')
    storage.setItem('reminders.donate_support_seen', '1')
    storage.setItem('donate_prompt_seen', '1')
    storage.setItem('donate_support_seen', '1')
    storage.setItem('support_seen', '1')
    storage.setItem('prompt_dismissed', '1')
    const state = migrateSupportStorage(storage)
    assert.equal(state.supportedForever, false)
    assert.equal(storage.getItem('reminders.donate_prompt_seen'), null)
    assert.equal(storage.getItem('reminders.donate_support_seen'), null)
    assert.equal(storage.getItem('donate_prompt_seen'), '1')
    assert.equal(storage.getItem('donate_support_seen'), '1')
    assert.equal(storage.getItem('support_seen'), '1')
    assert.equal(storage.getItem('prompt_dismissed'), '1')
  })

  it('横幅关闭键使用命名空间且只抑制当前版本', () => {
    markBannerDismissed(storage, 'v1')
    const state = migrateSupportStorage(storage)
    assert.equal(storage.getItem(SUPPORT_KEYS.bannerDismissedVersion), 'v1')
    assert.equal(storage.getItem('donate_banner_dismissed_version'), null)
    assert.equal(shouldShowBanner(state, 'v1'), false)
    assert.equal(shouldShowBanner(state, 'v2'), true)
  })

  it('历史支持记录不会挡住升级后的横幅', () => {
    storage.setItem(SUPPORT_KEYS.supportedVersion, 'v1')
    const state = migrateSupportStorage(storage)
    assert.equal(shouldShowBanner(state, 'v1'), false)
    assert.equal(shouldShowBanner(state, 'v2'), true)
    markBannerDismissed(storage, 'v2')
    assert.equal(shouldShowBanner(migrateSupportStorage(storage), 'v2'), false)
  })

  it('迁移本应用旧前缀横幅关闭版本', () => {
    storage.setItem('reminders.donate_banner_seen_version', 'v1')
    const state = migrateSupportStorage(storage)
    assert.equal(state.bannerDismissedVersion, 'v1')
    assert.equal(storage.getItem(SUPPORT_KEYS.bannerDismissedVersion), 'v1')
    assert.equal(storage.getItem('reminders.donate_banner_seen_version'), null)
  })
})
