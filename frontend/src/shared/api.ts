export const API_URL = (import.meta.env.VITE_API_URL ?? '').trim().replace(/\/$/, '')

// Backend write routes (delete case, storage writes) compare a bearer token with CASE_DELETE_TOKEN. The token ships in
// the public bundle, so it only keeps casual clients out. A missing or wrong token answers 401; when the backend has no
// CASE_DELETE_TOKEN the routes answer 404 (writes disabled).
const WRITE_TOKEN = (import.meta.env.VITE_CASE_DELETE_TOKEN ?? '').trim()

export const writeAuthHeaders = (): Record<string, string> => (WRITE_TOKEN ? { Authorization: `Bearer ${WRITE_TOKEN}` } : {})

const READ_TIMEOUT_MS = 30_000

export class ApiError extends Error {
  status: number
  body: unknown

  constructor(message: string, status: number, body: unknown) {
    super(message)
    this.status = status
    this.body = body
  }
}

/** JSON request to the backend; a non-2xx answer throws ApiError carrying the server's `error` text when it sent one. */
export async function request<T>(path: string, init?: RequestInit, failure = 'Falha na comunicação com o servidor'): Promise<T> {
  // Reads give up instead of loading forever when the storage behind the backend is down; writes may be legitimately long.
  const signal = init?.signal ?? (!init?.method || init.method === 'GET' ? AbortSignal.timeout(READ_TIMEOUT_MS) : undefined)
  try {
    return await readJson<T>(await fetch(`${API_URL}${path}`, { ...init, signal }), failure)
  } catch (error) {
    if (error instanceof DOMException && error.name === 'TimeoutError') throw new Error(`${failure}: o servidor demorou demais para responder. Tente recarregar a página.`)
    throw error
  }
}

export async function readJson<T>(response: Response, failure: string): Promise<T> {
  const text = await response.text()
  let body: unknown = null
  try {
    body = text ? JSON.parse(text) : null
  } catch {
    throw new ApiError(`${failure} (HTTP ${response.status}): resposta inválida do servidor.`, response.status, text)
  }
  if (!response.ok) {
    const error = body && typeof body === 'object' && 'error' in body && typeof body.error === 'string' ? body.error : `${failure} (HTTP ${response.status})`
    throw new ApiError(error, response.status, body)
  }
  return body as T
}

export const isNdjson = (response: Response) => (response.headers.get('content-type') ?? '').includes('application/x-ndjson')

/** Calls onEvent for each line of an application/x-ndjson body; a malformed line throws. */
export async function readNdjson<E>(response: Response, onEvent: (event: E) => void) {
  if (!response.body) throw new Error('O backend não disponibilizou o stream de progresso.')
  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  const consume = (line: string) => {
    if (!line.trim()) return
    let event: E
    try {
      event = JSON.parse(line)
    } catch {
      throw new Error('O backend enviou um evento de progresso inválido.')
    }
    onEvent(event)
  }
  for (;;) {
    const { value, done } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })
    const lines = buffer.split('\n')
    buffer = lines.pop() ?? ''
    lines.forEach(consume)
  }
  consume(buffer + decoder.decode())
}
