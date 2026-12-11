import { ApiError } from '@/api/client'

const HISTORY_BACKOFF = [60_000, 120_000, 300_000] as const

type PollState =
  | { mode: 'healthy' }
  | { mode: 'stopped' }
  | { mode: 'backing_off'; failures: number; lastErrorAt: number }

export interface HistoryQueryLike {
  queryHash: string
  state: {
    error: unknown
    errorUpdatedAt: number
  }
}

/**
 * Per-query-key polling policy for Prometheus history queries: stops on permanent
 * configuration errors and steps through bounded backoff on transient failures,
 * resetting cleanly whenever a query succeeds or its key changes.
 */
export function createHistoryPollPolicy() {
  const byHash = new Map<string, PollState>()

  return (query: HistoryQueryLike): number | false => {
    const err = query.state.error
    if (!err) {
      byHash.set(query.queryHash, { mode: 'healthy' })
      return 60_000
    }
    if (err instanceof ApiError && err.code === 'prometheus_unset') {
      byHash.set(query.queryHash, { mode: 'stopped' })
      return false
    }
    if (err instanceof ApiError && err.code !== 'prometheus_unreachable' && !err.passing) {
      byHash.set(query.queryHash, { mode: 'stopped' })
      return false
    }
    const prev = byHash.get(query.queryHash)
    const errorAt = query.state.errorUpdatedAt
    const failures =
      prev?.mode === 'backing_off'
        ? prev.lastErrorAt === errorAt
          ? prev.failures
          : prev.failures + 1
        : 1
    byHash.set(query.queryHash, { mode: 'backing_off', failures, lastErrorAt: errorAt })
    return HISTORY_BACKOFF[Math.min(failures - 1, HISTORY_BACKOFF.length - 1)]!
  }
}
