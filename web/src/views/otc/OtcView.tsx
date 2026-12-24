import { useMemo } from 'react'
import { Outlet, useLocation, useNavigate } from 'react-router-dom'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { viewEnter } from '@/views/shared'
import { cn } from '@/lib/utils'

// All OTC sub-routes live under /otc/<tab>. The hub provides a single
// sidebar entry, a top tab strip, and an animated outlet that renders the
// selected child view (options marketplace, contracts).

interface TabDef {
  value: string
  label: string
}

// The options marketplace is the default surface; its tab is labelled
// "Market". The legacy stock-offers portal (formerly the "Market" tab) has
// been removed — `/otc/market` now redirects to `/otc/options`.
const TABS: readonly TabDef[] = [
  { value: 'options', label: 'Market' },
  { value: 'contracts', label: 'Contracts' },
]

const DEFAULT_TAB = TABS[0].value

function extractTab(pathname: string): string {
  const match = pathname.match(/\/otc\/([^/]+)/)
  return match?.[1] ?? DEFAULT_TAB
}

export function OtcView() {
  const navigate = useNavigate()
  const location = useLocation()
  const currentTab = useMemo(() => extractTab(location.pathname), [location.pathname])

  return (
    <section data-testid="otc-view" className={cn('pt-6 pb-0 space-y-4', viewEnter)}>
      <div className="px-4 sm:px-6">
        <h1 className="text-2xl font-semibold tracking-tight">OTC Trading</h1>
        <p className="text-sm text-muted-foreground mt-1">
          Trade options directly with clients of this bank and of other banks: publish offers, bid
          on them and exercise your contracts.
        </p>
      </div>

      <Tabs value={currentTab} onValueChange={(v) => navigate(`/otc/${v}`)}>
        <TabsList className="mx-4 max-w-[calc(100%-2rem)] sm:mx-6">
          {TABS.map((tab) => (
            <TabsTrigger key={tab.value} value={tab.value}>
              {tab.label}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>

      <div className={viewEnter} key={currentTab}>
        <Outlet />
      </div>
    </section>
  )
}
