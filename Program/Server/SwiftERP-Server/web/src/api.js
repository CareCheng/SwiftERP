export const desktop = __SWIFTERP_DESKTOP__

export class ApiError extends Error {
  constructor(message, status = 0, code = '', requestId = '') {
    super(message)
    this.status = status
    this.code = code
    this.requestId = requestId
  }
}

export async function bridge(command, args) {
  const { invoke } = await import('@tauri-apps/api/core')
  try {
    return await invoke(command, args)
  } catch (error) {
    throw new ApiError(error?.message || String(error))
  }
}

export function configuredAddress() {
  return desktop ? bridge('configured_address').then(value => value ?? '') : Promise.resolve('')
}

export function connect(address) {
  return bridge('configure_server', { address })
}

export function newRequestKey() {
  return Array.from(crypto.getRandomValues(new Uint8Array(20)), value => value.toString(16).padStart(2, '0')).join('')
}

export function newDocumentId() {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  bytes[6] = (bytes[6] & 15) | 64
  bytes[8] = (bytes[8] & 63) | 128
  const hex = Array.from(bytes, value => value.toString(16).padStart(2, '0')).join('')
  return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join('-')
}

export async function api(path, { method = 'GET', body, key, version, timeout = 15_000, draftId, draft } = {}) {
  const headers = {}
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (key) headers['Idempotency-Key'] = key
  if (version) headers['If-Match'] = `"${version}"`
  let status, result
  try {
    if (desktop) {
      const response = await bridge('api_request', {
        request: { path, method, body: body ?? null, key: key ?? null, version: version ?? null, draft_id: draftId ?? null, draft: draft ?? null },
      })
      status = response.status
      result = response.body
    } else {
      const response = await fetch(`/api/v1${path}`, {
        method, headers, body: JSON.stringify(body), credentials: 'same-origin',
        redirect: 'error', cache: 'no-store', signal: AbortSignal.timeout(timeout),
      })
      status = response.status
      result = status === 204 ? null : await response.json()
    }
  } catch (error) {
    if (error instanceof ApiError) throw error
    throw new ApiError('无法连接服务端，请检查连接后重试')
  }
  if (status < 200 || status >= 300) {
    throw new ApiError(result?.message || '服务暂时无法处理请求', status, result?.code, result?.requestId)
  }
  return result
}

export function listPath(path, { cursor = '', query = '', warehouse = '', limit = 25, ...filters } = {}) {
  const params = new URLSearchParams({ limit: String(limit) })
  if (query) params.set('q', query)
  if (cursor) params.set('after', cursor)
  if (warehouse) params.set('warehouseId', warehouse)
  for (const [name, value] of Object.entries(filters)) if (value) params.set(name, value)
  return `${path}?${params}`
}

export async function printDocument() {
  if (desktop) await bridge('print_document')
  else window.print()
}

export function workspaceAction(action, id, draft) {
  return bridge('workspace_action', { action, id: id ?? null, draft: draft ?? null })
}
