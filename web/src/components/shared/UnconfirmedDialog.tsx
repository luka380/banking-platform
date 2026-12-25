import { useEffect, useReducer, useState, useSyncExternalStore } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { useAppSelector } from '@/hooks/useAppSelector'
import { settle, type TransactionKind } from '@/lib/api/execute'
import { parseApiError } from '@/lib/errors'
import {
  forget,
  leavePage,
  snapshot,
  subscribe,
  unconfirmedActions,
  UnknownResultError,
  type ActionKind,
  type UnconfirmedAction,
} from '@/lib/unconfirmed'
import { selectUserType } from '@/store/selectors/authSelectors'

const CLOCK_MS = 10_000

interface Look {
  path: string
  label: string
}

const ORDERS: Look = { path: '/orders', label: 'Open my orders' }
const CARDS: Look = { path: '/cards', label: 'Open my cards' }

const ACTIONS: Record<
  Exclude<ActionKind, TransactionKind>,
  { was: string; danger: string; look: Look; employee?: Look; notified?: boolean }
> = {
  order: { was: 'your order was placed', danger: 'trade twice', look: ORDERS },
  recurringOrder: {
    was: 'your recurring order was created',
    danger: 'buy twice every time',
    look: ORDERS,
  },
  fundInvestment: {
    was: 'the money was invested in the fund',
    danger: 'invest twice',
    look: { path: '/portfolio', label: 'Open my portfolio' },
    employee: { path: '/admin/profit/funds', label: 'Open the positions of the bank' },
  },
  fundPayout: {
    was: 'the fund paid out',
    danger: 'take the money out twice',
    look: { path: '/portfolio', label: 'Open my portfolio' },
    employee: { path: '/admin/profit/funds', label: 'Open the positions of the bank' },
  },
  loanRequest: {
    was: 'your loan request has arrived',
    danger: 'ask for two loans',
    look: { path: '/loans', label: 'Open my loans' },
    notified: true,
  },
  cardRequest: {
    was: 'your card request has arrived',
    danger: 'order two cards',
    look: CARDS,
    notified: true,
  },
  virtualCard: { was: 'the virtual card was created', danger: 'create two cards', look: CARDS },
  card: {
    was: 'the card was created',
    danger: 'create two cards',
    look: { path: '/admin/accounts', label: 'Open the accounts' },
  },
  account: {
    was: 'the account was opened',
    danger: 'open two accounts and pay the first deposit in twice',
    look: { path: '/admin/accounts', label: 'Open the accounts' },
  },
}

const TRANSACTIONS: Record<TransactionKind, { pages: string[]; look: Look }> = {
  payment: {
    pages: ['/payments/new'],
    look: { path: '/payments/history', label: 'Open my payments' },
  },
  transfer: {
    pages: ['/transfers/new', '/payments/transfer'],
    look: { path: '/transfers/history', label: 'Open my transfers' },
  },
}

interface MessageProps {
  title: string
  text: string
  label: string
  onLook: () => void
}

function Message({ title, text, label, onLook }: MessageProps) {
  return (
    <Dialog open>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{text}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button onClick={onLook}>{label}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

interface Outcome {
  status: 'made' | 'processing' | 'refused'
  reason?: string
}

/** Goes on asking the bank until it knows what has become of the payment. */
function TransactionMessage({
  kind,
  transaction,
  onLook,
}: {
  kind: TransactionKind
  transaction: NonNullable<UnconfirmedAction['transaction']>
  onLook: (known: boolean) => void
}) {
  const [outcome, setOutcome] = useState<Outcome | null>(null)
  const { id, challengeId } = transaction

  useEffect(() => {
    let open = true
    const ask = async () => {
      while (open) {
        try {
          const result = await settle(kind, id, challengeId)
          if (open) setOutcome({ status: result.status === 'processing' ? 'processing' : 'made' })
          return
        } catch (error) {
          if (error instanceof UnknownResultError) continue
          if (open) setOutcome({ status: 'refused', reason: parseApiError(error).message })
          return
        }
      }
    }
    void ask()
    return () => {
      open = false
    }
  }, [kind, id, challengeId])

  let title = `We do not know yet whether your ${kind} was made`
  let text = `The bank has not answered, and the money may already have moved. Do not make the ${kind} again. We keep asking the bank. You can also look at your ${kind}s first.`
  if (outcome?.status === 'made') {
    title = `Your ${kind} was made`
    text = 'The answer came late. The money moved once.'
  } else if (outcome?.status === 'processing') {
    title = `Your ${kind} is being processed`
    text = `The bank has not finished it yet. Do not make it again. Your ${kind}s show how it ends.`
  } else if (outcome?.status === 'refused') {
    title = `Your ${kind} was not made`
    text = `${outcome.reason} No money has moved, so you can make it again.`
  }
  return (
    <Message
      title={title}
      text={text}
      label={TRANSACTIONS[kind].look.label}
      onLook={() => onLook(outcome !== null)}
    />
  )
}

const isTransaction = (kind: ActionKind): kind is TransactionKind => kind in TRANSACTIONS

/**
 * Stands in front of the page while nobody knows whether something was paid or bought, so
 * that it is not done twice.
 */
export function UnconfirmedDialog() {
  useSyncExternalStore(subscribe, snapshot)
  const [, tick] = useReducer((n: number) => n + 1, 0)
  const { pathname } = useLocation()
  const navigate = useNavigate()
  const isEmployee = useAppSelector(selectUserType) === 'employee'

  useEffect(() => {
    const clock = setInterval(tick, CLOCK_MS)
    return () => clearInterval(clock)
  }, [])

  useEffect(() => leavePage, [pathname])

  // Payments are only in the way where a new one can be made.
  const action = unconfirmedActions().find(
    ({ kind }) => !isTransaction(kind) || TRANSACTIONS[kind].pages.includes(pathname)
  )
  if (!action) return null
  const { key, kind, transaction } = action

  if (isTransaction(kind)) {
    if (!transaction) return null
    return (
      <TransactionMessage
        key={key}
        kind={kind}
        transaction={transaction}
        onLook={(known) => {
          if (known) forget(key)
          navigate(TRANSACTIONS[kind].look.path)
        }}
      />
    )
  }

  const { was, danger, look, employee, notified } = ACTIONS[kind]
  const { path, label } = (isEmployee && employee) || look
  return (
    <Message
      key={key}
      title={`We do not know whether ${was}`}
      text={`The bank has not answered. Doing it again could ${danger}, so look first. ${
        notified ? 'If it has arrived, there is a notification under the bell.' : ''
      }`.trim()}
      label={label}
      onLook={() => {
        forget(key)
        navigate(path)
      }}
    />
  )
}
