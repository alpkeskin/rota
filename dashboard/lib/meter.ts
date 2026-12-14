import type { Meter } from "@/lib/types"
import { bytes, count } from "@/lib/format"

const dayMonth = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short" })

/**
 * A meter's value as text, by kind only (never by key, so any provider works):
 * money "8.50 USD" (no unit when the provider doesn't name a currency),
 * bytes "4.1 GB left of 10 GB", count "12", date "expires 12 Jan".
 */
export function formatMeter(m: Meter, now: Date = new Date()): string {
  switch (m.kind) {
    case "money": {
      if (m.value == null) return "—"
      const v = (m.value / 100).toFixed(2)
      return m.currency ? `${v} ${m.currency}` : v
    }
    case "bytes":
      if (m.value == null) return "—"
      return `${bytes(m.value)} left${m.limit ? ` of ${bytes(m.limit)}` : ""}`
    case "count":
      return count(m.value)
    case "date": {
      const d = m.date ? new Date(m.date) : null
      if (!d || Number.isNaN(d.getTime())) return "—"
      return `${d < now ? "expired" : "expires"} ${dayMonth.format(d)}`
    }
    default:
      return m.value != null ? count(m.value) : "—" // a kind a newer backend added
  }
}
