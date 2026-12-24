package handler

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	kafkaprod "github.com/exbanka/card-service/internal/kafka"
	"github.com/exbanka/card-service/internal/service"
	pb "github.com/exbanka/contract/cardpb"
	"github.com/exbanka/contract/identity"
	kafkamsg "github.com/exbanka/contract/kafka"
)

type VirtualCardGRPCHandler struct {
	pb.UnimplementedVirtualCardServiceServer
	cardService cardServiceFacade
	producer    producerFacade
}

func NewVirtualCardGRPCHandler(cardService *service.CardService, producer *kafkaprod.Producer) *VirtualCardGRPCHandler {
	return &VirtualCardGRPCHandler{cardService: cardService, producer: producer}
}

func (h *VirtualCardGRPCHandler) CreateVirtualCard(ctx context.Context, req *pb.CreateVirtualCardRequest) (*pb.CardResponse, error) {
	card, cvv, err := h.cardService.CreateVirtualCard(ctx, req.AccountNumber, req.OwnerId, req.CardBrand, req.UsageType, int(req.MaxUses), int(req.ExpiryMonths), req.CardLimit)
	if err != nil {
		return nil, err
	}

	if h.producer != nil && card.OwnerType == "client" {
		_ = h.producer.PublishGeneralNotification(ctx, kafkamsg.GeneralNotificationMessage{
			UserID:  card.OwnerID,
			Type:    "VIRTUAL_CARD_CREATED",
			Data:    map[string]string{"usage_type": card.UsageType},
			RefType: "card",
			RefID:   card.ID,
		})
	}

	resp := toCardResponse(card)
	resp.Cvv = cvv
	return resp, nil
}

// GetCardNumber returns the full number, and only to the client who owns the card.
func (h *VirtualCardGRPCHandler) GetCardNumber(ctx context.Context, req *pb.GetCardNumberRequest) (*pb.GetCardNumberResponse, error) {
	if !identity.FromIncoming(ctx).IsClient() {
		return nil, service.ErrForbidden
	}
	if err := requireCardOwnerByID(ctx, h.cardService, req.Id); err != nil {
		return nil, err
	}
	number, err := h.cardService.GetCardNumber(req.Id)
	if err != nil {
		return nil, err
	}
	return &pb.GetCardNumberResponse{CardNumber: number}, nil
}

func (h *VirtualCardGRPCHandler) SetCardPin(ctx context.Context, req *pb.SetCardPinRequest) (*pb.SetCardPinResponse, error) {
	if err := requireCardOwnerByID(ctx, h.cardService, req.Id); err != nil {
		return nil, err
	}
	if err := h.cardService.SetPin(req.Id, req.Pin, req.CurrentPin); err != nil {
		return nil, err
	}
	return &pb.SetCardPinResponse{Success: true, Message: "PIN set successfully"}, nil
}

func (h *VirtualCardGRPCHandler) VerifyCardPin(ctx context.Context, req *pb.VerifyCardPinRequest) (*pb.VerifyCardPinResponse, error) {
	if err := requireCardOwnerByID(ctx, h.cardService, req.Id); err != nil {
		return nil, err
	}
	valid, err := h.cardService.VerifyPin(req.Id, req.Pin)
	if err != nil {
		return nil, err
	}
	msg := "PIN verified"
	if !valid {
		msg = "incorrect PIN"
	}
	return &pb.VerifyCardPinResponse{Valid: valid, Message: msg}, nil
}

func (h *VirtualCardGRPCHandler) TemporaryBlockCard(ctx context.Context, req *pb.TemporaryBlockCardRequest) (*pb.CardResponse, error) {
	if err := requireCardOwnerByID(ctx, h.cardService, req.Id); err != nil {
		return nil, err
	}
	card, err := h.cardService.TemporaryBlockCard(ctx, req.Id, int(req.DurationHours), req.Reason)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, status.Errorf(codes.NotFound, "card not found")
		}
		return nil, err
	}
	return toCardResponse(card), nil
}

func (h *VirtualCardGRPCHandler) UseCard(ctx context.Context, req *pb.UseCardRequest) (*pb.UseCardResponse, error) {
	if err := h.cardService.UseCard(req.Id); err != nil {
		return nil, status.Errorf(codes.FailedPrecondition, "failed to use card: %v", err)
	}
	return &pb.UseCardResponse{Success: true}, nil
}
