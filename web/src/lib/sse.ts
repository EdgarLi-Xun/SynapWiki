import { ApiClientError } from './api'

export type SSEEvent = {
  event: string
  data: unknown
}

export async function postSSE(
  path: string,
  body: unknown,
  onEvent: (ev: SSEEvent) => void,
  signal?: AbortSignal,
  retry = true,
): Promise<void> {
  const response = await fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
    body: JSON.stringify(body),
    credentials: 'include',
    signal,
  })

  if (response.status === 401 && retry) {
    const refreshed = await fetch('/api/v1/auth/refresh', { method: 'POST', credentials: 'include', signal })
    if (refreshed.ok) {
      return postSSE(path, body, onEvent, signal, false)
    }
  }

  if (!response.ok) {
    let errBody: { code: string; message: string } = { code: 'HTTP_ERROR', message: response.statusText }
    try {
      const parsed = await response.json()
      if (parsed?.error) errBody = parsed.error
    } catch {
      // ignore non-json error bodies
    }
    throw new ApiClientError(response.status, errBody)
  }

  const reader = response.body?.getReader()
  if (!reader) return

  const decoder = new TextDecoder()
  let buffer = ''

  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })
    const normalized = buffer.replace(/\r\n/g, '\n')
    const blocks = normalized.split('\n\n')
    buffer = blocks.pop() ?? ''

    for (const block of blocks) {
      let event = 'message'
      const dataLines: string[] = []
      for (const line of block.split('\n')) {
        if (line.startsWith('event:')) {
          event = line.slice(6).trim()
        } else if (line.startsWith('data:')) {
          dataLines.push(line.slice(5).trim())
        }
      }
      if (!dataLines.length) continue
      const rawData = dataLines.join('\n')
      let parsed: unknown = rawData
      try {
        parsed = JSON.parse(rawData)
      } catch {
        // leave plain text
      }
      onEvent({ event, data: parsed })
    }
  }
}
