import { Outlet } from 'react-router-dom'
import { MobileMenu } from '@/components/layout/MobileMenu'
import { Sidebar } from '@/components/layout/Sidebar'
import { NotificationBell } from '@/components/notifications/NotificationBell'
import { TopProgressBar } from '@/components/shared/TopProgressBar'
import { UnconfirmedDialog } from '@/components/shared/UnconfirmedDialog'

export function AppLayout() {
  return (
    <div className="h-dvh flex overflow-hidden">
      <TopProgressBar />
      <UnconfirmedDialog />
      <Sidebar />
      <main className="relative min-w-0 flex-1 overflow-y-auto">
        <div className="sticky top-0 z-10 flex items-center gap-3 p-3 bg-background/80 backdrop-blur supports-[backdrop-filter]:bg-background/60 border-b">
          <MobileMenu />
          <div className="ml-auto">
            <NotificationBell />
          </div>
        </div>
        <Outlet />
      </main>
    </div>
  )
}
