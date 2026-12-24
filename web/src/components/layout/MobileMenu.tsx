import { useState } from 'react'
import { useLocation } from 'react-router-dom'
import { Dialog as DialogPrimitive } from '@base-ui/react/dialog'
import { Menu, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { SidebarContent } from '@/components/layout/Sidebar'

/** The menu of a narrow screen: a drawer that Escape, a tap outside or a choice closes. */
export function MobileMenu() {
  const { key } = useLocation()
  // The drawer belongs to the page on which it was opened, so opening a page closes it.
  const [openedOn, setOpenedOn] = useState<string | null>(null)

  return (
    <DialogPrimitive.Root
      open={openedOn === key}
      onOpenChange={(open) => setOpenedOn(open ? key : null)}
    >
      <DialogPrimitive.Trigger
        render={<Button variant="ghost" size="icon" className="md:hidden" aria-label="Open menu" />}
      >
        <Menu className="h-5 w-5" />
      </DialogPrimitive.Trigger>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Backdrop className="fixed inset-0 z-40 bg-black/40 md:hidden data-open:animate-in data-open:fade-in-0 data-closed:animate-out data-closed:fade-out-0" />
        <DialogPrimitive.Popup className="fixed inset-y-0 left-0 z-50 w-72 max-w-[85vw] outline-none duration-200 md:hidden data-open:animate-in data-open:slide-in-from-left data-closed:animate-out data-closed:slide-out-to-left">
          <DialogPrimitive.Title className="sr-only">Menu</DialogPrimitive.Title>
          <SidebarContent />
          <DialogPrimitive.Close
            render={
              <Button
                variant="ghost"
                size="icon"
                className="absolute top-3 right-3 text-sidebar-foreground/70"
                aria-label="Close menu"
              />
            }
          >
            <X className="h-5 w-5" />
          </DialogPrimitive.Close>
        </DialogPrimitive.Popup>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}
