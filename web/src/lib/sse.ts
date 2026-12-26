/**
 * POST 方式 SSE（Server-Sent Events）流式请求客户端模块。
 * 支持携带 JSON 请求体与 Cookie、401 自动刷新令牌重试、AbortSignal 取消以及事件块增量解析。
 */
import { ApiClientError } from './api'
import { getCurrentLocale } from '../i18n'

/** 解析后的单条 SSE 事件对象。 */
export type SSEEvent = {
  /** 事件类型名称（缺省为 "message"）。 */
  event: string
  /** 解析后的事件载荷（JSON 对象或纯文本回退值）。 */
  data: unknown
}

/**
 * 通过 POST 发起 SSE 流式请求并逐条回调解析出的事件。
 * @param path 目标 SSE 接口路径
 * @param body 将被 JSON 序列化的请求体数据
 * @param onEvent 每次解析出完整 SSE 事件时触发的回调函数
 * @param signal 可选的 AbortSignal，用于外部中断流式连接
 * @param retry 是否允许在 401 后尝试刷新令牌并重试一次，默认 true
 */
export async function postSSE(
  path: string,
  body: unknown,
  onEvent: (ev: SSEEvent) => void,
  signal?: AbortSignal,
  retry = true,
): Promise<void> {
  const locale = getCurrentLocale()
  // 发起 POST 请求并声明接受 text/event-stream 流式响应
  const response = await fetch(path, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Accept: 'text/event-stream',
      'X-Locale': locale,
      'Accept-Language': locale,
    },
    body: JSON.stringify(body),
    credentials: 'include',
    signal,
  })

  // 返回 401 且允许重试时，先刷新认证会话后再重放一次请求
  if (response.status === 401 && retry) {
    // 携带相同 AbortSignal 调用刷新接口
    const refreshed = await fetch('/api/v1/auth/refresh', { method: 'POST', credentials: 'include', signal })
    // 刷新成功后关闭 retry 并递归重放 SSE 请求
    if (refreshed.ok) {
      return postSSE(path, body, onEvent, signal, false)
    }
  }

  // 非 2xx 响应时尽量从 JSON 响应体提取 error 字段并抛出 ApiClientError
  if (!response.ok) {
    // 初始化基于 HTTP 状态文本的兜底错误对象
    let errBody: { code: string; message: string } = { code: 'HTTP_ERROR', message: response.statusText }
    try {
      // 尝试解析 JSON 错误体
      const parsed = await response.json()
      // 存在标准 error 字段时覆盖兜底错误
      if (parsed?.error) errBody = parsed.error
    } catch {
      // 忽略非 JSON 错误体，保留兜底错误信息
      // ignore non-json error bodies
    }
    // 抛出统一封装的 API 错误
    throw new ApiClientError(response.status, errBody)
  }

  // 获取可读响应流读取器；若浏览器或响应无流主体则直接结束
  const reader = response.body?.getReader()
  if (!reader) return

  // 创建流式 UTF-8 解码器以正确处理跨分片多字节字符
  const decoder = new TextDecoder()
  // 缓存尚未遇到空行分隔符的残余文本
  let buffer = ''

  // 持续读取流分片直到服务端关闭连接
  while (true) {
    // 读取下一段字节分片
    const { done, value } = await reader.read()
    // 读取结束时跳出循环
    if (done) break
    // 将当前分片按流式模式解码并追加到缓冲区
    buffer += decoder.decode(value, { stream: true })
    // 将 CRLF 统一规范化为 LF，便于按 "\n\n" 切分事件块
    const normalized = buffer.replace(/\r\n/g, '\n')
    // 按 SSE 标准空行分隔符切分事件块
    const blocks = normalized.split('\n\n')
    // 最后一个元素可能是不完整事件块，留回缓冲区等待后续分片
    buffer = blocks.pop() ?? ''

    // 逐个解析已完整的事件块
    for (const block of blocks) {
      // 默认事件名为 "message"
      let event = 'message'
      // 收集同一事件块内的所有 data 行
      const dataLines: string[] = []
      // 逐行解析 event: 与 data: 字段
      for (const line of block.split('\n')) {
        if (line.startsWith('event:')) {
          // 提取事件名称并去除首尾空白
          event = line.slice(6).trim()
        } else if (line.startsWith('data:')) {
          // 提取单行 data 内容并加入数组
          dataLines.push(line.slice(5).trim())
        }
      }
      // 跳过不包含 data 行的空块或注释块
      if (!dataLines.length) continue
      // 按换行符拼接多行 data 内容
      const rawData = dataLines.join('\n')
      // 默认将原始字符串作为数据载荷
      let parsed: unknown = rawData
      try {
        // 尝试按 JSON 解析 data 载荷
        parsed = JSON.parse(rawData)
      } catch {
        // 非 JSON 数据保留纯文本原样传递
        // leave plain text
      }
      // 回调通知调用方处理该条 SSE 事件
      onEvent({ event, data: parsed })
    }
  }
}
