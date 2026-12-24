import { Outlet } from 'react-router-dom'
import skyline from '@/assets/skyline.svg'

export function AuthLayout() {
  return (
    <div
      className="fixed inset-0 flex items-center justify-center bg-cover bg-center"
      style={{ backgroundImage: `url("${skyline}")` }}
    >
      <div className="w-full max-w-2xl p-4">
        <Outlet />
      </div>
    </div>
  )
}
