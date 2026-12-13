"use client"

import { useEffect, useState } from "react"
import Link from "next/link"
import { api } from "@/lib/api"
import type { ProviderInfo, ProxySource } from "@/lib/types"
import { PageHeader, Content, EmptyLine, LoadingLine } from "@/components/page-header"
import { HealthLine, Tag } from "@/components/status"
import { Button } from "@/components/ui/button"
import { count } from "@/lib/format"

// Capabilities a reader can act on; "preview" is a form detail, not a reason to pick a provider.
const CAPABILITY_LABELS: Record<string, string> = { targeting: "Targeting", balance: "Balance" }

const GUIDE_URL = "https://github.com/alpkeskin/rota/blob/main/docs/providers.md"

/** Sponsor links say where the visit came from; other providers' links are left as they are. */
function websiteFor(p: ProviderInfo): string {
  if (!p.sponsor) return p.website
  try {
    const u = new URL(p.website)
    u.searchParams.set("utm_content", "integrations")
    return u.toString()
  } catch {
    return p.website
  }
}

export default function IntegrationsPage() {
  const [providers, setProviders] = useState<ProviderInfo[]>([])
  const [sources, setSources] = useState<ProxySource[]>([])
  const [state, setState] = useState<"loading" | "ready" | "error">("loading")
  const [noLogo, setNoLogo] = useState<Set<string>>(new Set())

  const [attempt, setAttempt] = useState(0) // bumped by "Try again"

  useEffect(() => {
    let current = true
    Promise.all([api.getProviders(), api.getSources()])
      .then(([p, s]) => {
        if (!current) return
        setProviders(p.providers)
        setSources(s.sources)
        setState("ready")
      })
      .catch(() => current && setState("error"))
    return () => {
      current = false
    }
  }, [attempt])

  return (
    <>
      <PageHeader
        title="Integrations"
        description="Proxy providers Rota can import from. Sponsors are listed first."
      />
      <Content>
        {state === "loading" ? (
          <LoadingLine>Loading providers…</LoadingLine>
        ) : state === "error" ? (
          <div className="flex flex-wrap items-center gap-3 py-8">
            <HealthLine tone="critical">Couldn’t load the provider list. Check that the core API is running.</HealthLine>
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                setState("loading")
                setAttempt((n) => n + 1)
              }}
            >
              Try again
            </Button>
          </div>
        ) : providers.length === 0 ? (
          <EmptyLine>This build has no provider integrations. URL list sources still work from the Sources page.</EmptyLine>
        ) : (
          <ul className="border-border divide-border divide-y border-b">
            {providers.map((p) => {
              const connected = sources.filter((s) => s.provider === p.id).length
              const caps = p.capabilities.map((c) => CAPABILITY_LABELS[c]).filter(Boolean)
              const showLogo = p.sponsor && !noLogo.has(p.id)
              return (
                <li key={p.id} className="grid gap-x-6 gap-y-3 py-5 sm:grid-cols-[7.5rem_minmax(0,1fr)_auto] sm:items-start">
                  {/* Fixed column so a missing logo never shifts the text. */}
                  <div className={showLogo ? "" : "hidden sm:block"}>
                    {showLogo && (
                      // eslint-disable-next-line @next/next/no-img-element -- served by the core API, not by Next
                      <img
                        src={api.providerLogoUrl(p.id)}
                        alt=""
                        width={120}
                        height={50}
                        className="border-border rounded border"
                        onError={() => setNoLogo((prev) => new Set(prev).add(p.id))}
                      />
                    )}
                  </div>
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <h2 className="font-semibold tracking-tight">{p.name}</h2>
                      {p.sponsor && <Tag strong>Sponsor</Tag>}
                    </div>
                    <p className="text-muted-foreground">{p.description}</p>
                    {p.promo && <p className="text-muted-foreground">{p.promo}</p>}
                    {caps.length > 0 && <p>{caps.join(" · ")}</p>}
                  </div>
                  <div className="flex flex-col gap-3 sm:items-end">
                    <p className="text-muted-foreground num">
                      {connected === 0 ? "Not connected" : `Connected: ${count(connected)} ${connected === 1 ? "source" : "sources"}`}
                    </p>
                    <div className="flex flex-wrap gap-2">
                      <Button asChild>
                        <Link href={`/dashboard/sources?add=${encodeURIComponent(p.id)}`}>Connect</Link>
                      </Button>
                      <Button asChild variant="outline">
                        <a href={websiteFor(p)} target="_blank" rel="noopener noreferrer">
                          {p.sponsor ? `Create a ${p.name} account` : "Setup guide"}
                        </a>
                      </Button>
                    </div>
                  </div>
                </li>
              )
            })}
          </ul>
        )}
        {state === "ready" && (
          <p className="text-muted-foreground mt-6">
            Selling proxies? An integration is one Go file.{" "}
            <a href={GUIDE_URL} target="_blank" rel="noopener noreferrer" className="text-foreground font-medium underline-offset-4 hover:underline">
              Add your integration
            </a>
          </p>
        )}
      </Content>
    </>
  )
}
