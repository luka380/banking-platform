import { createSlice, createAsyncThunk, type PayloadAction } from '@reduxjs/toolkit'
import { createPayment, getPeerPaymentStatus } from '@/lib/api/payments'
import { createTransfer } from '@/lib/api/transfers'
import { parseApiError, notifyError } from '@/lib/errors'
import type {
  CreatePaymentRequest,
  CreateInternalTransferRequest,
  PeerPayment,
} from '@/types/payment'

export type PaymentFlowType = 'payment' | 'internal'

/** `peerStatus` is set for a payment to another bank, which needs no further step. */
export interface PaymentResult {
  id: number | string
  peerStatus?: string
}

export interface PaymentFlowState {
  step: 'form' | 'confirmation' | 'verification' | 'success'
  flowType: PaymentFlowType
  formData: CreatePaymentRequest | CreateInternalTransferRequest | null
  submitting: boolean
  error: string | null
  result: PaymentResult | null
  transactionId: number | null
  challengeId: number | null
  codeRequested: boolean
  verificationError: string | null
}

const initialState: PaymentFlowState = {
  step: 'form',
  flowType: 'payment',
  formData: null,
  submitting: false,
  error: null,
  result: null,
  transactionId: null,
  challengeId: null,
  codeRequested: false,
  verificationError: null,
}

const PEER_POLL_MS = 1000
const PEER_POLLS = 20

/** Waits for the other bank's answer. After 20 seconds the payment is left as pending. */
async function settlePeerPayment(started: PeerPayment): Promise<PeerPayment> {
  let payment = started
  for (
    let i = 0;
    i < PEER_POLLS && !['committed', 'rolled_back', 'failed'].includes(payment.status);
    i++
  ) {
    await new Promise((resolve) => setTimeout(resolve, PEER_POLL_MS))
    // The money may already be on its way, so a failed status check is not a failed payment.
    payment = await getPeerPaymentStatus(started.transaction_id).catch(() => payment)
  }
  return payment
}

export const submitPayment = createAsyncThunk(
  'payment/submit',
  async (
    payload: { type: PaymentFlowType; data: CreatePaymentRequest | CreateInternalTransferRequest },
    { rejectWithValue }
  ): Promise<PaymentResult | ReturnType<typeof rejectWithValue>> => {
    try {
      if (payload.type === 'internal') {
        const data = payload.data as CreateInternalTransferRequest
        return await createTransfer({
          from_account_number: data.from_account_number,
          to_account_number: data.to_account_number,
          amount: data.amount,
        })
      }
      const payment = await createPayment(payload.data as CreatePaymentRequest)
      if (!('transaction_id' in payment)) return payment

      const { transaction_id, status } = await settlePeerPayment(payment)
      if (status === 'rolled_back') {
        return rejectWithValue('The other bank did not accept the payment. No money was taken.')
      }
      if (status === 'failed') {
        return rejectWithValue('The payment did not finish. Ask the bank before you send it again.')
      }
      return { id: transaction_id, peerStatus: status }
    } catch (err: unknown) {
      notifyError(err)
      return rejectWithValue(parseApiError(err).message)
    }
  }
)

const paymentSlice = createSlice({
  name: 'payment',
  initialState,
  reducers: {
    setPaymentStep(state, action: PayloadAction<PaymentFlowState['step']>) {
      state.step = action.payload
    },
    setPaymentFlowType(state, action: PayloadAction<PaymentFlowType>) {
      state.flowType = action.payload
    },
    setPaymentFormData(
      state,
      action: PayloadAction<CreatePaymentRequest | CreateInternalTransferRequest>
    ) {
      state.formData = action.payload
    },
    setTransactionId(state, action: PayloadAction<number | null>) {
      state.transactionId = action.payload
    },
    setChallengeId(state, action: PayloadAction<number | null>) {
      state.challengeId = action.payload
    },
    setCodeRequested(state, action: PayloadAction<boolean>) {
      state.codeRequested = action.payload
    },
    setVerificationError(state, action: PayloadAction<string | null>) {
      state.verificationError = action.payload
    },
    resetPaymentFlow() {
      return initialState
    },
  },
  extraReducers: (builder) => {
    builder
      .addCase(submitPayment.pending, (state, action) => {
        state.submitting = true
        state.error = null
        state.flowType = action.meta.arg.type
      })
      .addCase(submitPayment.fulfilled, (state, action) => {
        state.submitting = false
        const result = action.payload as PaymentResult
        state.result = result
        if (typeof result.id !== 'number') {
          state.step = 'success'
          return
        }
        state.transactionId = result.id
        state.step = 'verification'
        state.codeRequested = true
      })
      .addCase(submitPayment.rejected, (state, action) => {
        state.submitting = false
        state.error = action.payload as string
      })
  },
})

export const {
  setPaymentStep,
  setPaymentFlowType,
  setPaymentFormData,
  setTransactionId,
  setChallengeId,
  setCodeRequested,
  setVerificationError,
  resetPaymentFlow,
} = paymentSlice.actions
export default paymentSlice.reducer
