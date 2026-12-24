package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	transactionpb "github.com/exbanka/contract/transactionpb"
)

// PeerTxDispatcherHandler serves /api/v3/me/payments. Payments to this bank and to
// other banks are created, approved and executed the same way by
// transaction-service, which sends the latter through interbank-service. This
// handler accepts the looser body of the inter-bank form and resolves inter-bank
// transaction ids. (Money for another bank is always a payment; transfers are
// between a client's own accounts.)
type PeerTxDispatcherHandler struct {
	tx          *TransactionHandler
	peerTx      transactionpb.PeerTxServiceClient
	ownBankCode string
}

// NewPeerTxDispatcherHandler constructs the dispatcher. ownBankCode is the
// 3-digit prefix of this bank (matches OWN_BANK_CODE env var; default "111").
func NewPeerTxDispatcherHandler(tx *TransactionHandler, peerTx transactionpb.PeerTxServiceClient, ownBankCode string) *PeerTxDispatcherHandler {
	return &PeerTxDispatcherHandler{tx: tx, peerTx: peerTx, ownBankCode: ownBankCode}
}

// CreatePayment stores a payment that waits for the client's code. For a receiver
// at another bank the amount may also be a string, "receiverAccount" is accepted
// for "to_account_number", and an explicit "currency" must match the sender's
// account.
//
// CreatePayment godoc
// @Summary      Create a payment (inside the bank or to another bank)
// @Description  Stores the payment as pending_verification; no money moves before POST /me/payments/{id}/execute with a verified challenge. The first three digits of the receiver's account are the code of its bank. A bank that is not registered returns 404.
// @Tags         payments
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        body body interface{} true "Payment request — see TransactionHandler.CreatePayment"
// @Success      201 {object} map[string]interface{}
// @Failure      400 {object} map[string]interface{}
// @Failure      404 {object} map[string]interface{}
// @Failure      409 {object} map[string]interface{}
// @Failure      500 {object} map[string]interface{}
// @Router       /api/v3/me/payments [post]
func (h *PeerTxDispatcherHandler) CreatePayment(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		apiError(c, http.StatusBadRequest, ErrValidation, "unreadable body")
		return
	}
	c.Request.Body = io.NopCloser(bytes.NewBuffer(body))

	var req struct {
		FromAccountNumber string          `json:"from_account_number"`
		ToAccountNumber   string          `json:"to_account_number"`
		ReceiverAccount   string          `json:"receiverAccount"`
		Amount            json.RawMessage `json:"amount"` // number or string
		Currency          string          `json:"currency"`
		RecipientName     string          `json:"recipient_name"`
		PaymentCode       string          `json:"payment_code"`
		ReferenceNumber   string          `json:"reference_number"`
		PaymentPurpose    string          `json:"payment_purpose"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		apiError(c, http.StatusBadRequest, ErrValidation, "invalid body")
		return
	}
	receiver := req.ToAccountNumber
	if receiver == "" {
		receiver = req.ReceiverAccount
	}
	if !h.isForeign(receiver) {
		h.tx.CreatePayment(c)
		return
	}

	amount, err := strconv.ParseFloat(strings.Trim(string(req.Amount), `"`), 64)
	if err != nil || amount <= 0 {
		apiError(c, http.StatusBadRequest, ErrValidation, "amount must be a positive number")
		return
	}
	if req.FromAccountNumber == "" {
		apiError(c, http.StatusBadRequest, ErrValidation, "from_account_number is required")
		return
	}
	h.tx.createPayment(c, createPaymentRequest{
		FromAccountNumber: req.FromAccountNumber,
		ToAccountNumber:   receiver,
		Amount:            amount,
		RecipientName:     req.RecipientName,
		PaymentCode:       req.PaymentCode,
		ReferenceNumber:   req.ReferenceNumber,
		PaymentPurpose:    req.PaymentPurpose,
		Currency:          req.Currency,
	})
}

// isForeign reports whether the account is at another bank, by its first three digits.
func (h *PeerTxDispatcherHandler) isForeign(receiver string) bool {
	return len(receiver) >= 3 && receiver[:3] != h.ownBankCode
}

// PreviewPayment is TransactionHandler.PreviewPayment, but knows which receivers
// are at another bank.
//
// @Summary      Preview payment
// @Tags         payments
// @Produce      json
// @Security     BearerAuth
// @Success      200  {object}  map[string]interface{}
// @Router       /api/v3/me/payments/preview [post]
func (h *PeerTxDispatcherHandler) PreviewPayment(c *gin.Context) {
	h.tx.previewPayment(c, h.isForeign)
}

// crossBankStatus resolves a cross-bank SI-TX transaction id (the
// peer_transaction_id of a payment to another bank). A numeric id is a normal intra-bank
// payment — it returns false so the caller delegates to the intra-bank handler.
// A non-numeric id is treated as a SI-TX transaction id and resolved via
// PeerTxService.GetTxStatus; the UUID is unguessable and is only ever handed to
// the initiator, so knowing it authorizes reading its status.
func (h *PeerTxDispatcherHandler) crossBankStatus(c *gin.Context, id string) bool {
	if _, err := strconv.ParseUint(id, 10, 64); err == nil {
		return false // numeric → intra-bank payment id
	}
	resp, err := h.peerTx.GetTxStatus(c.Request.Context(), &transactionpb.GetTxStatusRequest{TransactionId: id})
	if err != nil {
		handleGRPCError(c, err)
		return true
	}
	c.JSON(http.StatusOK, gin.H{
		"transaction_id": id,
		"status":         resp.GetState(),
		"role":           resp.GetOurRole(),
		"last_action_at": resp.GetLastActionAt(),
		"last_error":     resp.GetLastError(),
	})
	return true
}

// GetPaymentByID resolves the id in the cross-bank poll URL. A UUID-style id
// (cross-bank SI-TX send) is resolved via PeerTxService.GetTxStatus; a numeric
// id delegates to the intra-bank GetMyPayment handler.
//
// GetPaymentByID godoc
// @Summary      Get a payment by ID (or cross-bank SI-TX status by UUID)
// @Description  Numeric id → intra-bank payment. UUID id (peer_transaction_id of a payment to another bank) → SI-TX status {transaction_id, status, role, last_action_at, last_error}.
// @Tags         payments
// @Security     BearerAuth
// @Produce      json
// @Param        id path string true "Payment ID (numeric) or SI-TX transaction id (UUID)"
// @Success      200 {object} map[string]interface{}
// @Failure      404 {object} map[string]interface{}
// @Router       /api/v3/me/payments/{id} [get]
func (h *PeerTxDispatcherHandler) GetPaymentByID(c *gin.Context) {
	if h.crossBankStatus(c, c.Param("id")) {
		return
	}
	h.tx.GetMyPayment(c)
}

// GetCrossBankTxStatus resolves a cross-bank OTC trade's SI-TX transaction id to
// its status via PeerTxService.GetTxStatus. The :txid accepts either form a
// client may hold:
//   - the bare idem (the poll_url returned at dispatch), or
//   - the contract's `crossbank_tx_id` = "<peerCode>:<idem>" (from
//     GET /api/v3/me/otc/contracts → contracts[] remote rows carry it).
//
// The composite is split into (caller_peer_bank_code, transaction_id) so the
// lookup resolves on BOTH banks: the dispatching (sender) bank via its outbound
// row (bare idem), and the receiving bank via its inbound idempotence record
// keyed by (peerCode, idem). Capability-based: the id is only known to the
// trade's parties, so holding it authorizes reading its status.
//
// GetCrossBankTxStatus godoc
// @Summary      Cross-bank OTC transaction status (SI-TX)
// @Description  Resolves a cross-bank OTC trade's transaction id (bare idem, or the contract's "peerCode:idem" crossbank_tx_id) to {transaction_id, status, role, last_action_at, last_error}.
// @Tags         otc
// @Security     BearerAuth
// @Produce      json
// @Param        txid path string true "SI-TX transaction id (bare idem or 'peerCode:idem')"
// @Success      200 {object} map[string]interface{}
// @Failure      404 {object} map[string]interface{}
// @Router       /api/v3/me/otc/transactions/{txid}/status [get]
func (h *PeerTxDispatcherHandler) GetCrossBankTxStatus(c *gin.Context) {
	id := c.Param("txid")
	transactionID := id
	callerCode := ""
	if i := strings.IndexByte(id, ':'); i >= 0 {
		callerCode = id[:i]
		transactionID = id[i+1:]
	}
	resp, err := h.peerTx.GetTxStatus(c.Request.Context(), &transactionpb.GetTxStatusRequest{
		TransactionId:      transactionID,
		CallerPeerBankCode: callerCode,
	})
	if err != nil {
		handleGRPCError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"transaction_id": id,
		"status":         resp.GetState(),
		"role":           resp.GetOurRole(),
		"last_action_at": resp.GetLastActionAt(),
		"last_error":     resp.GetLastError(),
	})
}

// GetPaymentStatusByID is the status route's UUID-aware variant: a cross-bank
// SI-TX id resolves via GetTxStatus, a numeric id delegates to the intra-bank
// GetMyPaymentStatus.
//
// GetPaymentStatusByID godoc
// @Summary      Get a payment's status (or cross-bank SI-TX status by UUID)
// @Description  Numeric id → intra-bank payment status. UUID id (cross-bank) → SI-TX status.
// @Tags         payments
// @Security     BearerAuth
// @Produce      json
// @Param        id path string true "Payment ID (numeric) or SI-TX transaction id (UUID)"
// @Success      200 {object} map[string]interface{}
// @Failure      404 {object} map[string]interface{}
// @Router       /api/v3/me/payments/{id}/status [get]
func (h *PeerTxDispatcherHandler) GetPaymentStatusByID(c *gin.Context) {
	if h.crossBankStatus(c, c.Param("id")) {
		return
	}
	h.tx.GetMyPaymentStatus(c)
}
