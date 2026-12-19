import { useState } from 'react'
import { ArrowUpRight, ExternalLink } from 'lucide-react'
import { call, type Report } from './api'
import { errorMessage } from './format'
import { Feedback } from './ui'

// Sources links only to provider-returned URLs using backend index lookup.
export function Sources({
  report,
  symbol,
  compact = false,
  limit,
}: {
  report: Report
  symbol: string
  compact?: boolean
  limit?: number
}) {
  const [error, setError] = useState('')
  return (
    <div className={compact ? 'citations' : 'source-grid'}>
      {report.sources.slice(0, limit).map((src, i) => {
        const host = new URL(src.url).hostname.replace(/^www\./, '')
        return (
          <button
            key={src.url}
            title={src.url}
            onClick={() => call('source', { symbol, index: i }).catch((e) => setError(errorMessage(e)))}
          >
            {compact ? (
              <>
                <span>{i + 1}</span>
                {host}
                <ArrowUpRight />
              </>
            ) : (
              <>
                <span>{i + 1}</span>
                <div>
                  <strong>{src.title}</strong>
                  <small>{host}</small>
                </div>
                <ExternalLink />
              </>
            )}
          </button>
        )
      })}
      <Feedback text={error} />
    </div>
  )
}
