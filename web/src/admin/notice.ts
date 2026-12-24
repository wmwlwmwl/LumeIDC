import { ref } from 'vue'
import { fetchAdminNotifications, type AdminNotifications } from './api'

/**
 * 后台通知中心共享状态：顶栏角标与通知面板共用同一份数据，避免重复请求。
 * 打开面板时刷新，另有 60s 轮询保持角标最新。
 */
export const adminNotifications = ref<AdminNotifications>({
  ok: 0,
  pending: 0,
  partial: false,
  todos: [],
  messages: [],
  notices: [],
})

let started = false
let loadSeq = 0
let appliedSeq = 0
let lastSeq = 0

export async function loadAdminNotifications(): Promise<void> {
  const seq = ++loadSeq
  try {
    const data = await fetchAdminNotifications()
    if (data.partial) {
      // 部分失败结果只在不比已应用结果更旧时展示，且不推进完整响应序号，
      // 避免它挡住随后到达的完整结果。
      if (seq > lastSeq) {
        lastSeq = seq
        adminNotifications.value = data
      }
      return
    }
    // 只采用比已应用完整结果更新的成功响应；较新请求失败时，较早的成功结果仍可落地。
    if (seq > appliedSeq) {
      appliedSeq = seq
      lastSeq = Math.max(lastSeq, seq)
      adminNotifications.value = data
    }
  } catch {
    /* 静默：通知中心不可用不应打扰操作 */
  }
}

export function startAdminNoticePolling(): void {
  if (started) return
  started = true
  void loadAdminNotifications()
  // 页面隐藏时跳过轮询，切回可见时立即补一次，避免后台标签页持续请求。
  setInterval(() => {
    if (!document.hidden) void loadAdminNotifications()
  }, 60000)
  document.addEventListener('visibilitychange', () => {
    if (!document.hidden) void loadAdminNotifications()
  })
}
