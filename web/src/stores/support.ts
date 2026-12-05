import { defineStore } from 'pinia'
import { ref } from 'vue'
import { getVersion } from '../api/config'
import { donateSupport } from '../api/system'
import {
  SUPPORT_KEYS,
  markAutoPromptVersion as persistMarkAutoPromptVersion,
  markBannerDismissed as persistMarkBannerDismissed,
  migrateSupportStorage,
  shouldAutoPrompt,
  shouldShowBanner,
  type SupportSnapshot,
} from './support-storage'

// 赞赏支持状态：未支持过的用户每个版本首次打开自动弹一次，同版本不重复。
// 只有“已支持”意图或成功才永久停止自动弹；暂不支持、关闭、手动打开都只抑制当前版本。
export const useSupportStore = defineStore('support', () => {
  const initial = migrateSupportStorage(localStorage)
  const show = ref(false)
  const sending = ref(false)
  const errorText = ref('')

  const appVersion = ref('')
  const serverStartedAt = ref('')
  const supportedVersion = ref(initial.supportedVersion)
  const supportedForever = ref(initial.supportedForever)
  const donateSupported = ref(false)
  const bannerVisible = ref(false)
  const bannerDismissedVersion = ref(initial.bannerDismissedVersion)
  const autoPromptVersion = ref(initial.autoPromptVersion)
  let autoPromptAttempts = 0

  function snapshot(): SupportSnapshot {
    return {
      supportedVersion: supportedVersion.value,
      supportedForever: supportedForever.value,
      autoPromptVersion: autoPromptVersion.value,
      bannerDismissedVersion: bannerDismissedVersion.value,
    }
  }

  function markSupportedIntent() {
    supportedForever.value = true
    try { localStorage.setItem(SUPPORT_KEYS.supportedForever, '1') } catch { /* 隐私模式下不可用，忽略 */ }
    supportedVersion.value = appVersion.value || 'unknown'
    try { localStorage.setItem(SUPPORT_KEYS.supportedVersion, supportedVersion.value) } catch { /* 隐私模式下不可用，忽略 */ }
    refreshSupported()
    bannerVisible.value = false
    errorText.value = ''
  }

  function markAutoPromptVersion() {
    if (!appVersion.value) return
    autoPromptVersion.value = appVersion.value
    persistMarkAutoPromptVersion(localStorage, appVersion.value)
  }

  function refreshSupported() {
    // 横幅与“已支持”状态按当前版本判断：升级后旧支持记录不再隐藏横幅。
    donateSupported.value = !!appVersion.value && supportedVersion.value === appVersion.value
  }

  async function init(isAdmin: boolean, info?: { version?: string; startedAt?: string }) {
    if (!isAdmin) return
    if (info) {
      appVersion.value = info.version || ''
      serverStartedAt.value = info.startedAt || ''
    } else {
      try {
        const res = await getVersion()
        if (res.data?.code === 0 && res.data.data) {
          appVersion.value = res.data.data.version || ''
          serverStartedAt.value = res.data.data.startedAt || ''
        }
      } catch {
        /* 版本接口失败不影响使用 */
      }
    }

    refreshSupported()
    bannerVisible.value = shouldShowBanner(snapshot(), appVersion.value)
    autoPromptAttempts = 0
    setTimeout(scheduleAutoPrompt, 1500)
  }

  function hasOtherOpenModal() {
    if (typeof document === 'undefined') return false
    return [...document.querySelectorAll('.el-dialog, .n-modal-container, [role="dialog"]')].some(el => {
      const rect = el.getBoundingClientRect()
      const style = getComputedStyle(el)
      return rect.width > 0 && rect.height > 0 && style.display !== 'none' && style.visibility !== 'hidden'
    })
  }

  function scheduleAutoPrompt() {
    if (show.value || !shouldAutoPrompt(snapshot(), appVersion.value)) return
    if (hasOtherOpenModal()) {
      if (autoPromptAttempts < 3) {
        autoPromptAttempts += 1
        setTimeout(scheduleAutoPrompt, 1000)
      }
      return
    }
    // 自动提示只记录版本，不写永久支持标记。
    markAutoPromptVersion()
    show.value = true
  }

  function dismissBanner() {
    markAutoPromptVersion()
    if (appVersion.value) {
      bannerDismissedVersion.value = appVersion.value
      persistMarkBannerDismissed(localStorage, appVersion.value)
    }
    bannerVisible.value = false
  }

  function dismiss() {
    markAutoPromptVersion()
    show.value = false
    errorText.value = ''
  }

  async function confirmSupported(amount?: number): Promise<boolean> {
    sending.value = true
    errorText.value = ''
    let ok = false
    try {
      const res = await donateSupport(amount)
      ok = res.status === 200 && res.data?.code === 0 && res.data?.data?.ok === true
    } catch {
      ok = false
    }
    sending.value = false
    if (ok) {
      show.value = false
      bannerVisible.value = false
    } else {
      errorText.value = '发送失败，请稍后重试（不影响你的支持 ❤）'
    }
    return ok
  }

  function open() {
    markAutoPromptVersion()
    if (appVersion.value) {
      bannerDismissedVersion.value = appVersion.value
      persistMarkBannerDismissed(localStorage, appVersion.value)
    }
    bannerVisible.value = false
    errorText.value = ''
    show.value = true
  }

  return {
    show,
    sending,
    errorText,
    donateSupported,
    appVersion,
    serverStartedAt,
    supportedVersion,
    supportedForever,
    bannerVisible,
    bannerDismissedVersion,
    autoPromptVersion,
    markSupportedIntent,
    init,
    dismiss,
    dismissBanner,
    confirmSupported,
    open,
  }
})
