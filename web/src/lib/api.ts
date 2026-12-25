export type ApiError = {
  code: string
  message: string
  request_id?: string
  details?: unknown
}

export class ApiClientError extends Error {
  status: number
  code: string
  details?: unknown

  constructor(status: number, error: ApiError) {
    super(error.message)
    this.status = status
    this.code = error.code
    this.details = error.details
  }
}

type Envelope<T> = {
  data: T
  meta?: Record<string, unknown>
}

async function parseBody(response: Response) {
  const text = await response.text()
  if (!text) {
    return null
  }
  return JSON.parse(text)
}

export async function api<T>(path: string, init: RequestInit = {}, retry = true): Promise<T> {
  const headers = new Headers(init.headers)
  if (init.body && !(init.body instanceof FormData) && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }

  const response = await fetch(path, {
    ...init,
    headers,
    credentials: 'include',
  })

  if (response.status === 401 && retry && !path.includes('/auth/refresh') && !path.includes('/auth/login')) {
    const refreshed = await fetch('/api/v1/auth/refresh', { method: 'POST', credentials: 'include' })
    if (refreshed.ok) {
      return api<T>(path, init, false)
    }
  }

  const payload = await parseBody(response)
  if (!response.ok) {
    const error = payload?.error ?? { code: 'HTTP_ERROR', message: response.statusText }
    throw new ApiClientError(response.status, error)
  }
  return (payload as Envelope<T>).data
}
