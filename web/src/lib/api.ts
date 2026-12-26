/**
 * 前端统一 HTTP API 请求客户端模块。
 * 负责默认 JSON 请求头注入、Cookie 凭证携带、401 自动刷新令牌重试、
 * 响应信封解包以及统一错误对象封装。
 */

import { getCurrentLocale } from '../i18n'

/** 后端接口返回的标准化错误载荷结构。 */
export type ApiError = {
  /** 业务或 HTTP 错误码（如 HTTP_ERROR）。 */
  code: string
  /** 面向调用方或用户的错误描述信息。 */
  message: string
  /** 可选的服务端请求追踪标识，用于排查日志。 */
  request_id?: string
  /** 可选的补充错误详情（如字段校验结果等）。 */
  details?: unknown
}

/** 前端 API 请求失败时抛出的自定义错误类，携带 HTTP 状态码与业务错误码。 */
export class ApiClientError extends Error {
  /** HTTP 响应状态码。 */
  status: number
  /** 后端返回的业务错误码或兜底错误码。 */
  code: string
  /** 后端返回的可选错误详情数据。 */
  details?: unknown

  /**
   * 构造 API 客户端错误实例。
   * @param status HTTP 响应状态码
   * @param error 标准化错误对象
   */
  constructor(status: number, error: ApiError) {
    // 使用错误描述信息初始化基类 Error 的 message 属性
    super(error.message)
    // 记录 HTTP 状态码，便于调用方区分 401/403/404 等场景
    this.status = status
    // 记录业务错误码
    this.code = error.code
    // 透传可选的详细错误载荷
    this.details = error.details
  }
}

/** 后端成功响应的标准信封泛型结构。 */
type Envelope<T> = {
  /** 业务数据主体。 */
  data: T
  /** 可选的元信息（如分页参数、统计数据等）。 */
  meta?: Record<string, unknown>
}

/**
 * 安全解析 HTTP 响应体文本为 JSON；响应体为空时返回 null。
 * @param response Fetch 响应对象
 */
async function parseBody(response: Response) {
  // 先以纯文本读取响应体，避免 204 或空响应直接调用 response.json() 报错
  const text = await response.text()
  // 空响应体直接返回 null
  if (!text) {
    return null
  }
  // 将非空文本反序列化为 JSON 对象
  return JSON.parse(text)
}

/**
 * 发起带凭证的 API 请求并返回解包后的响应数据。
 * 遇到 401 且允许重试时，会自动调用刷新接口后再重放一次原请求。
 * @param path 请求路径
 * @param init 可选的 Fetch 请求配置
 * @param retry 是否允许在 401 后自动刷新令牌并重试一次，默认 true
 */
export async function api<T>(path: string, init: RequestInit = {}, retry = true): Promise<T> {
  // 基于传入的请求头构建可变的 Headers 实例
  const headers = new Headers(init.headers)
  const locale = getCurrentLocale()
  if (!headers.has('X-Locale')) {
    headers.set('X-Locale', locale)
  }
  if (!headers.has('Accept-Language')) {
    headers.set('Accept-Language', locale)
  }
  // 当存在非 FormData 请求体且未显式指定 Content-Type 时，默认按 JSON 提交
  if (init.body && !(init.body instanceof FormData) && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }

  // 发起实际 HTTP 请求并始终携带 Cookie 凭证
  const response = await fetch(path, {
    ...init,
    headers,
    credentials: 'include',
  })

  // 非刷新/登录接口返回 401 且尚可重试时，尝试静默刷新认证令牌
  if (response.status === 401 && retry && !path.includes('/auth/refresh') && !path.includes('/auth/login')) {
    // 向刷新接口发送 POST 请求以续期 Cookie
    const refreshed = await fetch('/api/v1/auth/refresh', { method: 'POST', credentials: 'include' })
    // 刷新成功后关闭 retry 标记并递归重放原请求，避免无限循环
    if (refreshed.ok) {
      return api<T>(path, init, false)
    }
  }

  // 解析响应体（可能为 JSON 对象或 null）
  const payload = await parseBody(response)
  // 非 2xx 响应时构造并抛出统一的 ApiClientError
  if (!response.ok) {
    // 优先使用后端返回的 error 字段，否则退回状态文本构造兜底错误
    const error = payload?.error ?? { code: 'HTTP_ERROR', message: response.statusText }
    throw new ApiClientError(response.status, error)
  }
  // 从响应信封中提取 data 字段并返回
  return (payload as Envelope<T>).data
}
