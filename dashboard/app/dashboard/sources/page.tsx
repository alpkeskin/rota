"use client"

import { useEffect, useState, useCallback, Suspense } from "react"
import { ChevronDown } from "lucide-react"
import { toast } from "sonner"
import { api } from "@/lib/api"
import { ProxySource, CreateSourceRequest, ProviderInfo, ProviderConfig } from "@/lib/types"
import { ProviderFields, providerDefaults, isEmptyValue } from "@/components/provider-fields"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogFooter } from "@/components/ui/dialog"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Switch } from "@/components/ui/switch"
import { Label } from "@/components/ui/label"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { PageHeader, Content, EmptyLine, LoadingLine } from "@/components/page-header"
import { StatStrip } from "@/components/stat-strip"
import { ErrorStatus, OkStatus, PendingStatus, RunningStatus, Tag } from "@/components/status"
import { count, formatDateTime, humanizeMinutes, relative } from "@/lib/format"
import { useUrlState } from "@/hooks/use-url-state"
import { MeterCell } from "@/components/meter"
import { SourceAlertsDialog } from "@/components/source-alerts-dialog"

const PROTOCOLS = ["http", "https", "socks4", "socks4a", "socks5"] as const
const DEFAULT_FORM: CreateSourceRequest = {
  name: "",
  url: "",
  protocol: "http",
  enabled: true,
  interval_minutes: 60,
  cleanup_enabled: false,
  cleanup_days: 7,
}

// ?add=<provider id> (from the Integrations page) opens "Add source" with that type chosen.
const URL_DEFAULTS = { add: "" }

export default function SourcesPage() {
  return (
    <Suspense fallback={<LoadingLine />}>
      <SourcesView />
    </Suspense>
  )
}

function SourcesView() {
  const [urlState, setUrlState] = useUrlState(URL_DEFAULTS)
  const [sources, setSources] = useState<ProxySource[]>([])
  const [loading, setLoading] = useState(true)
  const [fetchingId, setFetchingId] = useState<number | null>(null)
  const [enriching, setEnriching] = useState(false)

  const [dialogOpen, setDialogOpen] = useState(false)
  const [editSource, setEditSource] = useState<ProxySource | null>(null)
  const [form, setForm] = useState<CreateSourceRequest>(DEFAULT_FORM)
  const [providers, setProviders] = useState<ProviderInfo[]>([])
  const [config, setConfig] = useState<ProviderConfig>({})
  const provider = providers.find((p) => p.id === form.provider)
  const isProvider = !!form.provider
  // A provider that declares its own protocol field replaces the generic select.
  const providerProtocol = provider?.fields.some((f) => f.key === "protocol") ?? false
  const [saving, setSaving] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<ProxySource | null>(null)
  const [alertsFor, setAlertsFor] = useState<ProxySource | null>(null)
  const [refreshingId, setRefreshingId] = useState<number | null>(null)
  const hasBalance = (s: ProxySource) => !!providers.find((p) => p.id === s.provider)?.capabilities.includes("balance")

  const load = useCallback(async () => {
    try {
      const res = await api.getSources()
      setSources(res.sources)
    } catch {
      toast.error("Failed to load sources")
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    load()
    api.getProviders().then((r) => setProviders(r.providers)).catch(() => toast.error("Failed to load providers"))
  }, [load])

  const openCreate = useCallback((p?: ProviderInfo) => {
    setEditSource(null)
    setForm(p ? { ...DEFAULT_FORM, name: p.name, provider: p.id } : DEFAULT_FORM)
    setConfig(p ? providerDefaults(p.fields) : {})
    setDialogOpen(true)
  }, [])

  useEffect(() => {
    if (!urlState.add || providers.length === 0) return
    const p = providers.find((x) => x.id === urlState.add)
    if (p) openCreate(p)
    else toast.error("That integration isn't available in this build")
    setUrlState({ add: "" }, { replace: true })
  }, [urlState.add, providers, openCreate, setUrlState])

  const openEdit = (s: ProxySource) => {
    setEditSource(s)
    setForm({
      name: s.name,
      url: s.url,
      protocol: s.protocol,
      provider: s.provider,
      enabled: s.enabled,
      interval_minutes: s.interval_minutes,
      cleanup_enabled: s.cleanup_enabled,
      cleanup_days: s.cleanup_days || 7,
    })
    // Secrets come back masked; leaving them empty keeps the stored ones.
    const cfg: ProviderConfig = { ...s.provider_config }
    for (const f of providers.find((p) => p.id === s.provider)?.fields ?? []) {
      if (f.type === "secret") cfg[f.key] = ""
    }
    setConfig(cfg)
    setDialogOpen(true)
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!form.name.trim() || (!isProvider && !form.url.trim())) {
      toast.error(isProvider ? "Name is required" : "Name and URL are required")
      return
    }
    if (isProvider && !provider) {
      toast.error("Unknown provider")
      return
    }
    // The server validates fully; this catches empty required fields early.
    for (const f of provider?.fields ?? []) {
      if (f.required && !(editSource && f.type === "secret") && isEmptyValue(config[f.key])) {
        toast.error(`${f.label} is required`)
        return
      }
    }
    const req: CreateSourceRequest = isProvider
      ? {
          ...form,
          url: "",
          protocol: providerProtocol ? ((config.protocol as CreateSourceRequest["protocol"]) ?? "http") : form.protocol,
          provider_config: config,
        }
      : form
    setSaving(true)
    try {
      if (editSource) {
        await api.updateSource(editSource.id, req) // provider is fixed after create; the API ignores it
        toast.success("Source updated")
      } else {
        await api.createSource(req)
        toast.success("Source created")
      }
      setDialogOpen(false)
      load()
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed to save source")
    } finally {
      setSaving(false)
    }
  }

  const confirmDelete = async () => {
    if (!deleteTarget) return
    try {
      await api.deleteSource(deleteTarget.id)
      toast.success("Source deleted")
      load()
    } catch {
      toast.error("Failed to delete source")
    } finally {
      setDeleteTarget(null)
    }
  }

  const handleFetch = async (id: number) => {
    setFetchingId(id)
    try {
      const res = await api.fetchSourceNow(id)
      toast.success(`Imported ${res.imported} new proxies`)
      load()
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Fetch failed")
    } finally {
      setFetchingId(null)
    }
  }

  const handleRefreshBalance = async (s: ProxySource) => {
    setRefreshingId(s.id)
    try {
      const updated = await api.refreshSourceBalance(s.id)
      if (updated.balance_error) toast.error(`Balance check failed: ${updated.balance_error}`)
      else toast.success(`${s.name} balance updated`)
      load()
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Balance check failed")
    } finally {
      setRefreshingId(null)
    }
  }

  const handleEnrichGeo = async () => {
    setEnriching(true)
    try {
      const res = await api.enrichGeo()
      toast.success(`Geo queued ${res.queued} proxies`)
    } catch {
      toast.error("GeoIP enrichment failed")
    } finally {
      setEnriching(false)
    }
  }

  const toggleEnabled = async (s: ProxySource) => {
    try {
      await api.updateSource(s.id, { enabled: !s.enabled })
      load()
    } catch {
      toast.error("Failed to update source")
    }
  }

  const enabled = sources.filter((s) => s.enabled).length
  const withErrors = sources.filter((s) => s.last_error).length
  const showBalance = sources.some(hasBalance)
  const errorLines = sources.flatMap((s) => [
    ...(s.last_error ? [{ key: `${s.id}-fetch`, name: s.name, what: "Fetch", text: s.last_error }] : []),
    ...(s.balance_error ? [{ key: `${s.id}-balance`, name: s.name, what: "Balance check", text: s.balance_error }] : []),
  ])
  const imported = sources.reduce((s, x) => s + x.last_count, 0)
  const returned = sources.reduce((s, x) => s + x.last_total, 0)

  return (
    <>
      <PageHeader
        title="Sources"
        description="Remote text lists fetched on a schedule. Each fetch adds proxies that are new to the inventory; existing ones are left untouched."
      >
        <Button variant="outline" onClick={handleEnrichGeo} disabled={enriching}>
          {enriching ? "Resolving GeoIP…" : "Resolve GeoIP"}
        </Button>
        <Button onClick={() => openCreate()}>Add source</Button>
      </PageHeader>

      <StatStrip
        columns={4}
        stats={[
          { label: "Sources", value: count(sources.length), hint: `${count(enabled)} enabled` },
          { label: "Lines on last fetch", value: count(returned), hint: "summed across sources" },
          { label: "New on last fetch", value: count(imported), hint: "proxies not seen before" },
          {
            label: "Failing",
            value: count(withErrors),
            hint: withErrors ? "last fetch returned an error" : "every last fetch succeeded",
            tone: withErrors > 0 ? "critical" : sources.length > 0 ? "good" : "default",
          },
        ]}
      />

      <Content>
        {loading ? (
          <LoadingLine />
        ) : sources.length === 0 ? (
          <EmptyLine>No sources yet. Add a URL that serves one ip:port per line, or connect a proxy provider.</EmptyLine>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>URL</TableHead>
                <TableHead>Protocol</TableHead>
                <TableHead>Every</TableHead>
                <TableHead>Last fetch</TableHead>
                <TableHead className="text-right" title="Lines returned by the source on the last fetch">Lines</TableHead>
                <TableHead className="text-right" title="Proxies created on the last fetch">New</TableHead>
                <TableHead>Result</TableHead>
                {showBalance && <TableHead title="Provider balance from the last check">Balance</TableHead>}
                <TableHead title="Delete proxies missing from this source for this many days">Cleanup</TableHead>
                <TableHead>Enabled</TableHead>
                <TableHead className="w-8" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {sources.map((s) => (
                <TableRow key={s.id}>
                  <TableCell className="font-medium">{s.name}</TableCell>
                  <TableCell className="text-muted-foreground max-w-[16rem] truncate font-mono" title={s.provider ? undefined : s.url}>
                    {s.provider ? providerSummary(s, providers) : s.url}
                  </TableCell>
                  <TableCell className="text-muted-foreground font-mono">{s.protocol}</TableCell>
                  <TableCell className="num">{humanizeMinutes(s.interval_minutes)}</TableCell>
                  <TableCell className="text-muted-foreground" title={s.last_fetched_at ? formatDateTime(s.last_fetched_at) : undefined}>
                    {s.last_fetched_at ? relative(s.last_fetched_at) : "never"}
                  </TableCell>
                  <TableCell className="num text-right">{count(s.last_total)}</TableCell>
                  <TableCell className="num text-right font-medium">{count(s.last_count)}</TableCell>
                  <TableCell>
                    {fetchingId === s.id ? (
                      <RunningStatus>Fetching</RunningStatus>
                    ) : s.last_error ? (
                      <span title={s.last_error}>
                        <ErrorStatus>Error</ErrorStatus>
                      </span>
                    ) : s.last_fetched_at ? (
                      <OkStatus />
                    ) : (
                      <PendingStatus>Not fetched</PendingStatus>
                    )}
                  </TableCell>
                  {showBalance && (
                    <TableCell>
                      {refreshingId === s.id ? <RunningStatus>Checking</RunningStatus> : <MeterCell source={s} hasBalance={hasBalance(s)} />}
                    </TableCell>
                  )}
                  <TableCell className="text-muted-foreground">{s.cleanup_enabled ? `after ${s.cleanup_days}d` : "—"}</TableCell>
                  <TableCell>
                    <Switch checked={s.enabled} onCheckedChange={() => toggleEnabled(s)} aria-label={`${s.name} enabled`} />
                  </TableCell>
                  <TableCell className="text-right">
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button variant="ghost" size="icon-sm" aria-label={`Actions for ${s.name}`}>
                          <ChevronDown aria-hidden />
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuItem onClick={() => handleFetch(s.id)} disabled={fetchingId === s.id}>Fetch now</DropdownMenuItem>
                        <DropdownMenuItem onClick={() => openEdit(s)}>Edit</DropdownMenuItem>
                        {hasBalance(s) && (
                          <>
                            <DropdownMenuSeparator />
                            <DropdownMenuItem onClick={() => handleRefreshBalance(s)} disabled={refreshingId === s.id}>Refresh balance</DropdownMenuItem>
                            <DropdownMenuItem onClick={() => setAlertsFor(s)}>Balance alerts…</DropdownMenuItem>
                          </>
                        )}
                        <DropdownMenuSeparator />
                        <DropdownMenuItem variant="destructive" onClick={() => setDeleteTarget(s)}>Delete</DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {errorLines.length > 0 && (
          <div className="mt-6 space-y-1">
            <p className="label">Last errors</p>
            {errorLines.map((e) => (
              <p key={e.key} className="text-muted-foreground">
                <span className="text-foreground font-medium">{e.name}</span>
                <span className="ml-2">{e.what}:</span>
                <span className="ml-2 font-mono">{e.text}</span>
              </p>
            ))}
          </div>
        )}
      </Content>

      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent className="max-h-[90vh] overflow-y-auto">
          <form onSubmit={handleSave} className="space-y-4">
            <DialogHeader>
              <DialogTitle>{editSource ? "Edit source" : "Add source"}</DialogTitle>
              <DialogDescription>
                {editSource ? "Changes apply from the next scheduled fetch." : "The first fetch runs on the next scheduler tick, or now via “Fetch now”."}
              </DialogDescription>
            </DialogHeader>
            <div className="space-y-1.5">
              <Label htmlFor="src-name">Name</Label>
              <Input id="src-name" placeholder="Public HTTP list" required value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
            </div>
            {!editSource && (
              <div className="space-y-1.5">
                <Label htmlFor="src-type">Type</Label>
                <Select
                  value={form.provider ?? "url"}
                  onValueChange={(v) => {
                    const p = providers.find((x) => x.id === v)
                    setForm({ ...form, provider: p?.id })
                    setConfig(p ? providerDefaults(p.fields) : {})
                  }}
                >
                  <SelectTrigger id="src-type" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="url">URL list</SelectItem>
                    {providers.map((p) => (
                      <SelectItem key={p.id} value={p.id}>
                        {p.name}
                        {p.sponsor ? " · Sponsor" : ""}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            )}
            {isProvider ? (
              provider && (
                <>
                  <div className="border-border border-b pb-4">
                    <div className="space-y-1">
                      <div className="flex items-center gap-2">
                        <span className="font-semibold tracking-tight">{provider.name}</span>
                        {provider.sponsor && <Tag strong>Sponsor</Tag>}
                      </div>
                      <p className="text-muted-foreground">{provider.description}</p>
                      {provider.promo && <p className="text-muted-foreground">{provider.promo}</p>}
                      <a href={provider.website} target="_blank" rel="noopener noreferrer" className="font-medium underline-offset-4 hover:underline">
                        {provider.sponsor ? `Get a ${provider.name} account` : "Setup guide"}
                      </a>
                    </div>
                  </div>
                  <ProviderFields fields={provider.fields} value={config} onChange={setConfig} editing={!!editSource} previewId={provider.capabilities.includes("preview") ? provider.id : undefined} />
                </>
              )
            ) : (
              <div className="space-y-1.5">
                <Label htmlFor="src-url">URL</Label>
                <Input id="src-url" className="font-mono" placeholder="https://example.com/proxies.txt" required value={form.url} onChange={(e) => setForm({ ...form, url: e.target.value })} />
                <p className="text-muted-foreground text-[0.6875rem] leading-4">Plain text, one ip:port per line.</p>
              </div>
            )}
            <div className="grid grid-cols-2 gap-3">
              {!providerProtocol && (
                <div className="space-y-1.5">
                  <Label htmlFor="src-protocol">Protocol</Label>
                  <Select value={form.protocol} onValueChange={(v) => setForm({ ...form, protocol: v as CreateSourceRequest["protocol"] })}>
                    <SelectTrigger id="src-protocol" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {PROTOCOLS.map((p) => (
                        <SelectItem key={p} value={p}>{p.toUpperCase()}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              )}
              <div className="space-y-1.5">
                <Label htmlFor="src-interval">Fetch every (minutes)</Label>
                <Input id="src-interval" type="number" min={1} value={form.interval_minutes} onChange={(e) => setForm({ ...form, interval_minutes: parseInt(e.target.value) || 60 })} />
              </div>
            </div>
            <div className="flex items-center justify-between gap-4">
              <Label htmlFor="src-enabled" className="text-foreground">Enabled</Label>
              <Switch id="src-enabled" checked={form.enabled} onCheckedChange={(v) => setForm({ ...form, enabled: v })} />
            </div>
            <div className="border-border space-y-3 border-t pt-4">
              <div className="flex items-start justify-between gap-4">
                <div>
                  <Label htmlFor="src-cleanup" className="text-foreground">Remove stale proxies</Label>
                  <p className="text-muted-foreground mt-1 text-[0.6875rem] leading-4">
                    Delete proxies that this source stopped listing for longer than the threshold. Proxies still in the response are never deleted.
                  </p>
                </div>
                <Switch id="src-cleanup" checked={!!form.cleanup_enabled} onCheckedChange={(v) => setForm({ ...form, cleanup_enabled: v })} />
              </div>
              {form.cleanup_enabled && (
                <div className="space-y-1.5">
                  <Label htmlFor="src-cleanup-days">Delete after (days)</Label>
                  <Input
                    id="src-cleanup-days"
                    type="number"
                    min={1}
                    max={365}
                    value={form.cleanup_days ?? 7}
                    onChange={(e) => setForm({ ...form, cleanup_days: Math.max(1, Math.min(365, parseInt(e.target.value) || 7)) })}
                  />
                </div>
              )}
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setDialogOpen(false)}>Cancel</Button>
              <Button type="submit" disabled={saving}>{saving ? "Saving…" : editSource ? "Save changes" : "Add source"}</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <SourceAlertsDialog source={alertsFor} onOpenChange={(o) => !o && setAlertsFor(null)} />

      <AlertDialog open={!!deleteTarget} onOpenChange={(o) => !o && setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete “{deleteTarget?.name}”?</AlertDialogTitle>
            <AlertDialogDescription>Scheduled fetches stop. Proxies it already imported stay in the inventory.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction onClick={confirmDelete}>Delete</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

/** "Acme · isp, residential": provider name plus its first select-type value. */
function providerSummary(s: ProxySource, providers: ProviderInfo[]): string {
  const p = providers.find((x) => x.id === s.provider)
  if (!p) return s.provider ?? ""
  const f = p.fields.find((x) => x.type === "multiselect" || x.type === "select")
  const v = f ? s.provider_config?.[f.key] : undefined
  const shown = Array.isArray(v) ? v.join(", ") : typeof v === "string" ? v : ""
  return shown ? `${p.name} · ${shown}` : p.name
}
