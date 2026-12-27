/**
 * scripts/ops/gh-retry.mjs
 *
 * Bounded transient-error retry helper for GitHub CLI / API calls.
 * Retries only clearly transient transport and 5xx errors; authentication,
 * permission, validation, and semantic errors fail immediately.
 */

import { setTimeout as delay } from 'node:timers/promises'

const NON_TRANSIENT_PATTERNS = [
  /\bHTTP\s+4(?:00|01|03|04|05|09|12|22)\b/i,
  /Branch not protected/i,
  /clean status/i,
  /already ready/i,
  /pull request is clean/i,
  /head drifted/i,
  /expectedHeadOid/i,
  /not enabled/i,
  /\bNot Found\b/i,
  /Bad credentials/i,
  /Invalid (?:required status check|branch rules|check runs)/i,
]

const TRANSIENT_PATTERNS = [
  /\bEOF\b/i,
  /unexpected EOF/i,
  /TLS handshake timeout/i,
  /i\/o timeout/i,
  /Client\.Timeout exceeded/i,
  /net\/http: request canceled/i,
  /client connection lost/i,
  /\bGOAWAY\b/i,
  /broken pipe/i,
  /\bETIMEDOUT\b/i,
  /\bECONNRESET\b/i,
  /\bECONNREFUSED\b/i,
  /\bEPIPE\b/i,
  /\bENOTFOUND\b/i,
  /\bEAI_AGAIN\b/i,
  /socket hang up/i,
  /connection reset/i,
  /connection timed out/i,
  /stream error:/i,
  /\bHTTP\s+50[0234]\b/i,
  /\b500\s+Internal Server Error\b/i,
  /\b50[234]\s+(?:Bad Gateway|Service Unavailable|Gateway Timeout)\b/i,
  /Something went wrong while executing your query/i,
  /context deadline exceeded/i,
]

export function isTransientGhError(error) {
  if (!error) return false
  const text = [error.message, error.stderr, error.code]
    .filter((part) => part !== undefined && part !== null)
    .map(String)
    .join('\n')
  if (!text.trim()) return false
  if (NON_TRANSIENT_PATTERNS.some((pattern) => pattern.test(text))) {
    return false
  }
  return TRANSIENT_PATTERNS.some((pattern) => pattern.test(text))
}

export async function withTransientRetry(
  fn,
  { maxAttempts = 4, baseDelayMs = 1000, sleep = delay, onRetry } = {},
) {
  const attempts = Math.max(1, maxAttempts)
  let lastError
  for (let attempt = 1; attempt <= attempts; attempt += 1) {
    try {
      return await fn(attempt)
    } catch (error) {
      lastError = error
      if (attempt >= attempts || !isTransientGhError(error)) {
        throw error
      }
      const waitMs = baseDelayMs * 2 ** (attempt - 1)
      if (typeof onRetry === 'function') {
        onRetry(error, attempt, attempts, waitMs)
      }
      if (waitMs > 0) await sleep(waitMs)
    }
  }
  throw lastError
}
