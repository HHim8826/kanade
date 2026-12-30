import { Said, lang, tr } from './i18n.js';
import { reasonSaid } from './reasons.js';
// Thin client for /api/v1. The session lives in an HttpOnly cookie; every request carries the
// header the server requires from cookie-authenticated clients (CSRF protection).

export class ApiError extends Said {
  constructor(status, say, body, retryAfter = 0) {
    super(say);
    this.status = status;
    this.body = body;
    this.retryAfter = retryAfter; // seconds the server asked to wait before trying again
  }
}

// retryAfter reads Retry-After: seconds or a date.
function retryAfter(res) {
  const v = res.headers.get('Retry-After');
  if (!v) return 0;
  const n = /^\d+$/.test(v.trim()) ? Number(v) : (Date.parse(v) - Date.now()) / 1000;
  return Number.isFinite(n) && n > 0 ? Math.min(Math.ceil(n), 3600) : 0;
}

// unreadable says what went wrong when the answer is not Kanade's JSON: an error page from the proxy
// in front of the server (Cloudflare and the like), never shown as it is (review #79).
function unreadable(status) {
  if (status === 502 || status === 503 || status === 504 || (status >= 520 && status <= 530)) {
    return tr('暫時連不上伺服器（HTTP {status}），可能正在重新啟動或網路不穩，請稍後再試。', { status });
  }
  return status >= 200 && status < 300 ? tr('伺服器的回應無法讀取，請稍後再試。') : tr('伺服器回應錯誤（HTTP {status}），請稍後再試。', { status });
}

let onUnauthorized = () => {};
export function setUnauthorizedHandler(f) {
  onUnauthorized = f;
}

export async function api(method, path, body, opts = {}) {
  // The language shown, for the few things the server says itself (the page a sign-in ends on).
  const headers = { 'X-Requested-With': 'kanade', 'Accept-Language': lang.get().code };
  let payload;
  if (body instanceof Blob || body instanceof ArrayBuffer) {
    payload = body;
    if (opts.contentType) headers['Content-Type'] = opts.contentType;
  } else if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    payload = JSON.stringify(body);
  }
  // timeout (ms) gives up on a server that does not answer, for reads a page cannot show without.
  const signal = opts.timeout ? AbortSignal.any([AbortSignal.timeout(opts.timeout), ...(opts.signal ? [opts.signal] : [])]) : opts.signal;
  let res, text;
  try {
    res = await fetch('/api/v1' + path, { method, headers, body: payload, credentials: 'same-origin', signal, keepalive: !!opts.keepalive });
    text = await res.text();
  } catch (e) { // status 0: no answer at all; the browser's own words for it ("Failed to fetch") say little
    if (e.name === 'AbortError') throw e;
    throw new ApiError(0, () => (e.name === 'TimeoutError' ? tr('伺服器沒有回應，請稍後再試') : tr('連不上伺服器，請檢查網路後再試')));
  }
  if (res.status === 401 && !opts.allow401) onUnauthorized();
  let data = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    throw new ApiError(res.status, () => unreadable(res.status), null, retryAfter(res));
  }
  if (!res.ok) {
    const said = () => reasonSaid(data) || (data && data.error ? tr('伺服器回報：{error}', { error: data.error }) : unreadable(res.status));
    throw new ApiError(res.status, said, data, retryAfter(res));
  }
  return data;
}

// inTurn sends what changes one thing (of) a request at a time: two on their way together may be taken
// the other way round, and what the first asked would stand (review #342).
const turns = new Map();
export function inTurn(of, send) {
  const sent = (turns.get(of) || Promise.resolve()).then(send);
  const over = sent.catch(() => {}).then(() => { if (turns.get(of) === over) turns.delete(of); });
  turns.set(of, over);
  return sent;
}

export const get = (path, opts) => api('GET', path, undefined, opts);
export const post = (path, body, opts) => api('POST', path, body, opts);

// q: lite.Quality for a song re-encoded for lite mode (player.js LITE).
export const streamURL = (assetId, q) => `/api/v1/stream/${assetId}${q ? '?q=' + q : ''}`;
export const coverURL = (coverId, size = 300) => (coverId ? `/api/v1/covers/${coverId}?size=${size}` : null);
