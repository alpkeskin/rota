"use client"

import { useEffect, useState } from "react"
import { api } from "@/lib/api"
import type { ProviderConfig, ProviderField, TargetPreview } from "@/lib/types"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Checkbox } from "@/components/ui/checkbox"
import { Switch } from "@/components/ui/switch"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"

const hint = "text-muted-foreground text-[0.6875rem] leading-4"

/** Config seeded from the fields' defaults (multiselects start empty). */
export function providerDefaults(fields: ProviderField[]): ProviderConfig {
  const cfg: ProviderConfig = {}
  for (const f of fields) {
    if (f.default !== undefined) cfg[f.key] = f.default
    else if (f.type === "multiselect") cfg[f.key] = []
  }
  return cfg
}

/** True when a field holds no value (empty string, empty list, unset). */
export function isEmptyValue(v: unknown): boolean {
  return v === undefined || v === null || (typeof v === "string" && v.trim() === "") || (Array.isArray(v) && v.length === 0)
}

interface Props {
  fields: ProviderField[]
  value: ProviderConfig
  onChange: (next: ProviderConfig) => void
  /** Editing an existing source: secrets come back masked; empty keeps the stored value. */
  editing: boolean
  /** Provider id, when the provider has the "preview" capability. */
  previewId?: string
}

/** Renders a provider's config form from the schema the backend declares. */
export function ProviderFields({ fields, value, onChange, editing, previewId }: Props) {
  const set = (key: string, v: unknown) => onChange({ ...value, [key]: v })

  return (
    <>
      {fields.map((f) => {
        const id = `pf-${f.key}`
        const str = typeof value[f.key] === "string" ? (value[f.key] as string) : ""
        const help = f.help ? <p className={hint}>{f.help}</p> : null

        if (f.type === "multiselect") {
          const selected = Array.isArray(value[f.key]) ? (value[f.key] as string[]) : []
          return (
            <fieldset key={f.key} className="space-y-2">
              <legend className="label mb-2">{f.label}</legend>
              {f.options?.map((o) => (
                <div key={o.value} className="flex items-center gap-2">
                  <Checkbox
                    id={`${id}-${o.value}`}
                    checked={selected.includes(o.value)}
                    onCheckedChange={(on) => set(f.key, on ? [...selected, o.value] : selected.filter((x) => x !== o.value))}
                  />
                  <Label htmlFor={`${id}-${o.value}`} className="text-foreground font-normal">{o.label}</Label>
                </div>
              ))}
              {help}
            </fieldset>
          )
        }

        if (f.type === "bool") {
          return (
            <div key={f.key} className="space-y-1.5">
              <div className="flex items-center justify-between gap-4">
                <Label htmlFor={id} className="text-foreground">{f.label}</Label>
                <Switch id={id} checked={value[f.key] === true} onCheckedChange={(on) => set(f.key, on)} />
              </div>
              {help}
            </div>
          )
        }

        let control
        if (f.type === "select") {
          control = (
            <Select value={str} onValueChange={(v) => set(f.key, v)}>
              <SelectTrigger id={id} className="w-full">
                <SelectValue placeholder="Choose…" />
              </SelectTrigger>
              <SelectContent>
                {f.options?.map((o) => (
                  <SelectItem key={o.value} value={o.value}>{o.label}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          )
        } else if (f.type === "number") {
          control = (
            <Input
              id={id}
              type="number"
              value={typeof value[f.key] === "number" ? String(value[f.key]) : ""}
              onChange={(e) => set(f.key, e.target.value === "" ? undefined : Number(e.target.value))}
            />
          )
        } else if (f.type === "country") {
          control = (
            <Input id={id} className="font-mono" maxLength={2} placeholder="any" value={str} onChange={(e) => set(f.key, e.target.value.trim().toLowerCase())} />
          )
        } else {
          // text, secret, and any type a newer backend adds
          const secret = f.type === "secret"
          control = (
            <Input
              id={id}
              type={secret ? "password" : "text"}
              className="font-mono"
              autoComplete="off"
              placeholder={secret && editing ? "unchanged" : undefined}
              value={str}
              onChange={(e) => set(f.key, e.target.value)}
            />
          )
        }

        return (
          <div key={f.key} className="space-y-1.5">
            <Label htmlFor={id}>{f.label}</Label>
            {control}
            {help}
          </div>
        )
      })}
      {previewId && <TargetPreviewBlock providerId={previewId} config={value} />}
    </>
  )
}

const SAMPLE_TARGET = "country-us-session-abc123-ttl-30m"

/** What the provider would dial for a sample client target, refreshed as the templates change. */
function TargetPreviewBlock({ providerId, config }: { providerId: string; config: ProviderConfig }) {
  const [result, setResult] = useState<{ preview?: TargetPreview; error?: string } | null>(null)

  useEffect(() => {
    let current = true
    const t = setTimeout(() => {
      api
        .previewProviderTarget(providerId, config, SAMPLE_TARGET)
        .then((preview) => current && setResult({ preview }))
        .catch((err) => current && setResult({ error: err instanceof Error ? err.message : "Preview failed" }))
    }, 400)
    return () => {
      current = false
      clearTimeout(t)
    }
  }, [providerId, config])

  return (
    <div className="border-border space-y-2 border-t pt-4" aria-live="polite">
      <p className="label">Preview</p>
      <p className={hint}>
        A client connecting as <span className="font-mono">alice-{SAMPLE_TARGET}</span> reaches the gateway as:
      </p>
      {result === null ? (
        <p className="text-muted-foreground">Rendering…</p>
      ) : result.error ? (
        <p className="text-critical">Can&apos;t render the sample: {result.error}</p>
      ) : (
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1">
          {(["address", "username", "password"] as const).map((k) => (
            <div key={k} className="contents">
              <dt className="text-muted-foreground capitalize">{k}</dt>
              <dd className="font-mono break-all">{result.preview?.[k] || "—"}</dd>
            </div>
          ))}
        </dl>
      )}
    </div>
  )
}
