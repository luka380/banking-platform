import { Navigate } from 'react-router-dom'
import { LoginForm } from '@/views/auth/components/LoginForm'
import { BackendSelector } from '@/views/auth/components/BackendSelector'
import { useAppDispatch } from '@/hooks/useAppDispatch'
import { useAppSelector } from '@/hooks/useAppSelector'
import { loginThunk } from '@/store/slices/authSlice'
import { selectIsAuthenticated, selectUserType } from '@/store/selectors/authSelectors'
import type { LoginRequest } from '@/types/auth'

export function LoginView() {
  const dispatch = useAppDispatch()
  const isAuthenticated = useAppSelector(selectIsAuthenticated)
  const userType = useAppSelector(selectUserType)
  const { status, error } = useAppSelector((state) => state.auth)

  if (isAuthenticated) {
    if (userType === 'client') {
      return <Navigate to="/home" replace />
    } else if (userType === 'employee') {
      return <Navigate to="/admin/accounts" replace />
    }
  }

  const handleSubmit = (data: LoginRequest) => {
    dispatch(loginThunk(data))
  }

  return (
    <div className="space-y-3">
      <div className="rounded-lg bg-card/95 backdrop-blur p-3 shadow-sm border">
        <BackendSelector />
      </div>
      <LoginForm onSubmit={handleSubmit} isLoading={status === 'loading'} error={error} />
    </div>
  )
}
