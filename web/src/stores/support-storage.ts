// 支持作者状态统一存储在 reminders. 命名空间下，避免飞牛同源网关跨应用污染。
export const SUPPORT_KEYS = {
  supportedVersion: 'reminders.donate_supported_version',
  supportedForever: 'reminders.donate_supported_forever',
  autoPromptVersion: 'reminders.donate_auto_prompt_version',
  bannerDismissedVersion: 'reminders.donate_banner_dismissed_version',
} as const

const LEGACY_APP_KEYS = {
  supported: 'reminders.donate_supported',
  promptSeen: 'reminders.donate_prompt_seen',
  supportSeen: 'reminders.donate_support_seen',
  promptDismissed: 'reminders.donate_prompt_dismissed',
  dismissedVersion: 'reminders.donate_dismissed_version',
  dismissedStart: 'reminders.donate_dismissed_start',
  bannerSeenVersion: 'reminders.donate_banner_seen_version',
  bannerDismissed: 'reminders.donate_banner_dismissed',
} as const

export interface SupportStorage {
  getItem(key: string): string | null
  setItem(key: string, value: string): void
  removeItem(key: string): void
}

export interface SupportSnapshot {
  supportedVersion: string
  supportedForever: boolean
  autoPromptVersion: string
  bannerDismissedVersion: string
}

function read(storage: SupportStorage, key: string): string {
  try {
    return storage.getItem(key) || ''
  } catch {
    return ''
  }
}

function write(storage: SupportStorage, key: string, value: string) {
  try {
    storage.setItem(key, value)
  } catch {
    /* 隐私模式下不可用，忽略 */
  }
}

function remove(storage: SupportStorage, key: string) {
  try {
    storage.removeItem(key)
  } catch {
    /* 隐私模式下不可用，忽略 */
  }
}

export function migrateSupportStorage(storage: SupportStorage): SupportSnapshot {
  const supportedVersion = read(storage, SUPPORT_KEYS.supportedVersion)
  const supportedForever = read(storage, SUPPORT_KEYS.supportedForever) === '1'
    || read(storage, LEGACY_APP_KEYS.supported) === '1'
    || !!supportedVersion

  if (supportedForever) write(storage, SUPPORT_KEYS.supportedForever, '1')

  const autoPromptVersion = read(storage, SUPPORT_KEYS.autoPromptVersion)
    || read(storage, LEGACY_APP_KEYS.dismissedVersion)
  if (autoPromptVersion) write(storage, SUPPORT_KEYS.autoPromptVersion, autoPromptVersion)

  const bannerDismissedVersion = read(storage, SUPPORT_KEYS.bannerDismissedVersion)
    || read(storage, LEGACY_APP_KEYS.bannerSeenVersion)
    || read(storage, LEGACY_APP_KEYS.bannerDismissed)
  if (bannerDismissedVersion) write(storage, SUPPORT_KEYS.bannerDismissedVersion, bannerDismissedVersion)

  // 只迁移/清理可证明属于 reminders 的旧前缀键；裸 donate_* 等键绝不读取或删除。
  Object.values(LEGACY_APP_KEYS).forEach(key => remove(storage, key))

  return { supportedVersion, supportedForever, autoPromptVersion, bannerDismissedVersion }
}

export function markSupported(storage: SupportStorage, version: string) {
  if (version) write(storage, SUPPORT_KEYS.supportedVersion, version)
  write(storage, SUPPORT_KEYS.supportedForever, '1')
}

export function markAutoPromptVersion(storage: SupportStorage, version: string) {
  if (version) write(storage, SUPPORT_KEYS.autoPromptVersion, version)
}

export function markBannerDismissed(storage: SupportStorage, version: string) {
  if (version) write(storage, SUPPORT_KEYS.bannerDismissedVersion, version)
}

export function shouldAutoPrompt(state: SupportSnapshot, version: string): boolean {
  return !!version
    && !state.supportedForever
    && state.supportedVersion !== version
    && state.autoPromptVersion !== version
}

export function shouldShowBanner(state: SupportSnapshot, version: string): boolean {
  return !!version
    && state.supportedVersion !== version
    && state.bannerDismissedVersion !== version
}
