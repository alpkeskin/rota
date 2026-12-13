"use client"

import { AlertTriangle } from "lucide-react"
import type { ProxySource } from "@/lib/types"
import { formatMeter } from "@/lib/meter"
import { relative } from "@/lib/format"

/** Balance column of a provider source: one line per meter, label first. */
export function MeterCell({ source, hasBalance }: { source: ProxySource; hasBalance: boolean }) {
  if (!hasBalance) return <span className="text-muted-foreground">—</span>
  const meters = source.balance ?? []
  return (
    <div className="space-y-0.5">
      {meters.length === 0 && !source.balance_error && <span className="text-muted-foreground">not checked yet</span>}
      {meters.map((m) => (
        <div key={m.key} className="whitespace-nowrap">
          <span className="text-muted-foreground">{m.label}</span> <span className="num">{formatMeter(m)}</span>
        </div>
      ))}
      {source.balance_error && (
        <div className="text-warning flex items-center gap-1 whitespace-nowrap" title={source.balance_error}>
          <AlertTriangle className="size-3.5 shrink-0" strokeWidth={1.75} aria-hidden />
          <span>{meters.length ? "last check failed" : "check failed"}</span>
        </div>
      )}
      {source.balance_checked_at && meters.length > 0 && (
        <div className="text-muted-foreground text-[0.6875rem] leading-4">checked {relative(source.balance_checked_at)}</div>
      )}
    </div>
  )
}
