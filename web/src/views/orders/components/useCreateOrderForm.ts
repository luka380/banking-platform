import { useState } from 'react'
import { compareDecimals, isDecimal } from '@/lib/utils/decimal'
import type { OrderDirection, OrderType, CreateOrderPayload } from '@/types/order'
import type { RecurringOrderInterval } from '@/types/recurringOrder'
import type { Account } from '@/types/account'

interface UseCreateOrderFormArgs {
  defaultDirection: OrderDirection
  listingId?: number
  accounts: Account[]
  depositAccounts?: Account[]
  schedulingEnabled?: boolean
}

const WHOLE_NUMBER = /^[1-9]\d*$/

const noProblems = {
  account: null,
  depositAccount: null,
  limitValue: null,
  stopValue: null,
  quantity: null,
}

/** The chosen account while it is still offered, otherwise the first one. */
function pickAccount(accounts: Account[], chosen: number | undefined): number | undefined {
  return accounts.some((a) => a.id === chosen) ? chosen : accounts[0]?.id
}

function priceError(value: string): string | null {
  const price = value.trim()
  return isDecimal(price) && compareDecimals(price, '0') > 0
    ? null
    : 'Enter a price greater than 0, such as 41.80'
}

export function useCreateOrderForm({
  defaultDirection,
  listingId,
  accounts,
  depositAccounts,
  schedulingEnabled,
}: UseCreateOrderFormArgs) {
  const isForex = depositAccounts !== undefined
  const [orderType, setOrderType] = useState<OrderType>('market')
  const [quantity, setQuantity] = useState('')
  const [limitValue, setLimitValue] = useState('')
  const [stopValue, setStopValue] = useState('')
  const [allOrNone, setAllOrNone] = useState(false)
  const [margin, setMargin] = useState(false)
  const [chosenAccountId, setAccountId] = useState<number>()
  const [chosenDepositAccountId, setDepositAccountId] = useState<number>()
  const accountId = pickAccount(accounts, chosenAccountId)
  // The two sides of a forex order need two different accounts.
  const depositAccountId = pickAccount(
    depositAccounts?.filter((a) => a.id !== accountId) ?? [],
    chosenDepositAccountId
  )
  const [submitted, setSubmitted] = useState(false)
  const [schedule, setSchedule] = useState(false)
  const [frequency, setFrequency] = useState<RecurringOrderInterval>('monthly')

  const showLimit = orderType === 'limit' || orderType === 'stop_limit'
  const showStop = orderType === 'stop' || orderType === 'stop_limit'
  const showScheduling = Boolean(schedulingEnabled) && orderType === 'market'
  const isScheduling = showScheduling && schedule

  const problems = {
    account: accountId ? null : 'Choose an account',
    depositAccount: !isForex || depositAccountId ? null : 'Choose a deposit account',
    limitValue: showLimit ? priceError(limitValue) : null,
    stopValue: showStop ? priceError(stopValue) : null,
    quantity: WHOLE_NUMBER.test(quantity.trim()) ? null : 'Enter a whole number greater than 0',
  }
  const isValid = Object.values(problems).every((problem) => problem === null)

  /** Runs the action when everything is filled in; otherwise shows what is missing. */
  const submit = (action: (payload: CreateOrderPayload) => void) => {
    setSubmitted(true)
    if (isValid) action(buildPayload())
  }

  const buildPayload = (): CreateOrderPayload => ({
    direction: defaultDirection,
    order_type: orderType,
    quantity: Number(quantity),
    all_or_none: allOrNone,
    margin,
    ...(listingId ? { listing_id: listingId } : {}),
    ...(showLimit && limitValue ? { limit_value: limitValue.trim() } : {}),
    ...(showStop && stopValue ? { stop_value: stopValue.trim() } : {}),
    ...(accountId ? { account_id: accountId } : {}),
    ...(isForex && depositAccountId
      ? { base_account_id: depositAccountId, security_type: 'forex' }
      : {}),
  })

  return {
    isForex,
    orderType,
    setOrderType,
    quantity,
    setQuantity,
    limitValue,
    setLimitValue,
    stopValue,
    setStopValue,
    allOrNone,
    setAllOrNone,
    margin,
    setMargin,
    accountId,
    setAccountId,
    depositAccountId,
    setDepositAccountId,
    schedule,
    setSchedule,
    frequency,
    setFrequency,
    showLimit,
    showStop,
    showScheduling,
    isScheduling,
    errors: submitted ? problems : noProblems,
    submit,
  }
}
