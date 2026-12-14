"use client"

import { useEffect, useState } from "react"
import { toast } from "sonner"
import { api } from "@/lib/api"
import type { Meter, ProxySource, SourceAlertRule } from "@/lib/types"
import { formatMeter } from "@/lib/meter"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogFooter } from "@/components/ui/dialog"

const GB = 1024 ** 3

/** Thresholds are typed in the unit people think in; the API stores the meter's own unit. */
const UNIT: Record<Meter["kind"], { label: string; toApi: (v: number) => number; fromApi: (v: number) => number; step: string }> = {
  money: { label: "", toApi: (v) => Math.round(v * 100), fromApi: (v) => v / 100, step: "0.01" },
  bytes: { label: "GB", toApi: (v) => Math.round(v * GB), fromApi: (v) => Math.round((v / GB) * 10) / 10, step: "0.1" },
  count: { label: "", toApi: (v) => Math.round(v), fromApi: (v) => v, step: "1" },
  date: { label: "days left", toApi: (v) => Math.round(v), fromApi: (v) => v, step: "1" },
}

interface Draft {
  below: string
  webhook_url: string
  cooldown_minutes: string
}

const hint = "text-muted-foreground text-[0.6875rem] leading-4"

export function SourceAlertsDialog({ source, onOpenChange }: { source: ProxySource | null; onOpenChange: (open: boolean) => void }) {
  const [rules, setRules] = useState<SourceAlertRule[] | null>(null)
  const [drafts, setDrafts] = useState<Record<string, Draft>>({})
  const [busy, setBusy] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)
  const meters = source?.balance ?? []

  useEffect(() => {
    if (!source) return
    let current = true
    api
      .listSourceAlertRules(source.id)
      .then((list) => {
        if (!current) return
        setRules(list)
        const next: Record<string, Draft> = {}
        for (const m of source.balance ?? []) {
          const r = list.find((x) => x.meter_key === m.key)
          next[m.key] = r
            ? { below: String(UNIT[m.kind]?.fromApi(r.below) ?? r.below), webhook_url: r.webhook_url, cooldown_minutes: String(r.cooldown_minutes) }
            : { below: "", webhook_url: list[0]?.webhook_url ?? "", cooldown_minutes: "60" }
        }
        setDrafts(next)
      })
      .catch(() => current && setFailed(true))
    return () => {
      current = false
      setRules(null)
      setFailed(false)
    }
  }, [source])

  const save = async (m: Meter) => {
    if (!source) return
    const d = drafts[m.key]
    const below = Number(d.below)
    if (d.below.trim() === "" || Number.isNaN(below) || below < 0) {
      toast.error(`Enter a threshold of 0 or more for ${m.label}`)
      return
    }
    setBusy(m.key)
    try {
      const rule = await api.upsertSourceAlertRule(source.id, m.key, {
        enabled: true,
        below: (UNIT[m.kind] ?? UNIT.count).toApi(below),
        webhook_url: d.webhook_url.trim(),
        cooldown_minutes: parseInt(d.cooldown_minutes) || 60,
      })
      setRules((prev) => [...(prev ?? []).filter((r) => r.meter_key !== m.key), rule])
      // Most people use one webhook: offer it to the meters that don't have one yet.
      setDrafts((prev) => Object.fromEntries(Object.entries(prev).map(([k, v]) => [k, v.webhook_url ? v : { ...v, webhook_url: rule.webhook_url }])))
      toast.success(`${m.label} alert saved`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed to save alert")
    } finally {
      setBusy(null)
    }
  }

  const remove = async (m: Meter) => {
    if (!source) return
    setBusy(m.key)
    try {
      await api.deleteSourceAlertRule(source.id, m.key)
      setRules((prev) => (prev ?? []).filter((r) => r.meter_key !== m.key))
      setDrafts((prev) => ({ ...prev, [m.key]: { ...prev[m.key], below: "" } }))
      toast.success(`${m.label} alert removed`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed to remove alert")
    } finally {
      setBusy(null)
    }
  }

  return (
    <Dialog open={!!source} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>Balance alerts · {source?.name}</DialogTitle>
          <DialogDescription>
            Fires a webhook when a figure drops below its threshold after a balance check, at most once per cooldown.
          </DialogDescription>
        </DialogHeader>
        {failed ? (
          <p className="text-muted-foreground">Couldn’t load the alert rules. Close and try again.</p>
        ) : meters.length === 0 ? (
          <p className="text-muted-foreground">No balance yet. Run “Refresh balance” first; alerts attach to the figures it returns.</p>
        ) : rules === null ? (
          <p className="text-muted-foreground">Loading alert rules…</p>
        ) : (
          <div className="divide-border divide-y">
            {meters.map((m) => {
              const d = drafts[m.key] ?? { below: "", webhook_url: "", cooldown_minutes: "60" }
              const unit = UNIT[m.kind] ?? UNIT.count
              const existing = rules.some((r) => r.meter_key === m.key)
              const set = (patch: Partial<Draft>) => setDrafts((prev) => ({ ...prev, [m.key]: { ...d, ...patch } }))
              const id = `alert-${m.key}`
              return (
                <form
                  key={m.key}
                  className="space-y-3 py-4 first:pt-0"
                  onSubmit={(e) => {
                    e.preventDefault()
                    save(m)
                  }}
                >
                  <p>
                    <span className="font-medium">{m.label}</span>
                    <span className="text-muted-foreground"> · now {formatMeter(m)}</span>
                    {existing && <span className="text-muted-foreground"> · alert on</span>}
                  </p>
                  <div className="grid grid-cols-2 gap-3">
                    <div className="space-y-1.5">
                      <Label htmlFor={`${id}-below`}>Alert below{unit.label ? ` (${unit.label})` : ""}</Label>
                      <Input id={`${id}-below`} type="number" min={0} step={unit.step} required value={d.below} onChange={(e) => set({ below: e.target.value })} />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor={`${id}-cooldown`}>Cooldown (minutes)</Label>
                      <Input id={`${id}-cooldown`} type="number" min={1} value={d.cooldown_minutes} onChange={(e) => set({ cooldown_minutes: e.target.value })} />
                    </div>
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor={`${id}-url`}>Webhook URL</Label>
                    <Input id={`${id}-url`} className="font-mono" placeholder="https://hooks.slack.com/…" required value={d.webhook_url} onChange={(e) => set({ webhook_url: e.target.value })} />
                  </div>
                  <div className="flex flex-wrap justify-end gap-2">
                    {existing && (
                      <Button type="button" variant="outline" disabled={busy === m.key} onClick={() => remove(m)}>
                        Remove alert
                      </Button>
                    )}
                    <Button type="submit" disabled={busy === m.key}>{busy === m.key ? "Saving…" : existing ? "Save alert" : "Add alert"}</Button>
                  </div>
                </form>
              )
            })}
          </div>
        )}
        <p className={hint}>
          Any URL receives the JSON payload. For a Telegram topic use the bot&apos;s sendMessage endpoint; the text is generated:{" "}
          <span className="font-mono break-all">https://api.telegram.org/bot&lt;TOKEN&gt;/sendMessage?chat_id=&lt;-100…&gt;&amp;message_thread_id=&lt;topic&gt;</span>
        </p>
        <p className={`${hint} font-mono`}>{'{ event: "source.low_balance", source_id, source_name, provider, meter, below, fired_at }'}</p>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>Close</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
