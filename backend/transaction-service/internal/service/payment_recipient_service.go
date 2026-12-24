package service

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"google.golang.org/grpc/codes"
	"gorm.io/gorm"

	"github.com/exbanka/contract/shared/svcerr"
	"github.com/exbanka/transaction-service/internal/model"
	"github.com/exbanka/transaction-service/internal/repository"
)

// ErrPaymentRecipientNotFound — caller referenced a payment recipient that
// doesn't exist. Surfaces as gRPC NotFound → HTTP 404 at the gateway.
// Defined locally rather than in errors.go because the recipient service
// is the only place it's produced.
var ErrPaymentRecipientNotFound = svcerr.New(codes.NotFound, "payment recipient not found")

type PaymentRecipientService struct {
	repo *repository.PaymentRecipientRepository
}

func NewPaymentRecipientService(repo *repository.PaymentRecipientRepository) *PaymentRecipientService {
	return &PaymentRecipientService{repo: repo}
}

// Errors for a recipient that nobody could pay.
var (
	ErrRecipientName    = svcerr.New(codes.InvalidArgument, "the recipient needs a name of at most 255 characters")
	ErrRecipientAccount = svcerr.New(codes.InvalidArgument, "an account number has 18 digits, for example 111000112345678911 or 111-0001123456789-11")

	accountWithDashes = regexp.MustCompile(`^(\d{3})-(\d{1,13})-(\d{2})$`)
	iban              = regexp.MustCompile(`^RS\d{2}(\d{18})$`)
	accountDigits     = regexp.MustCompile(`^\d{18}$`)
)

// checkRecipient trims the name and writes the account number with 18 digits: in the form
// with dashes, the zeros in the middle can be left out.
func checkRecipient(pr *model.PaymentRecipient) error {
	pr.RecipientName = strings.TrimSpace(pr.RecipientName)
	if pr.RecipientName == "" || utf8.RuneCountInString(pr.RecipientName) > 255 {
		return ErrRecipientName
	}
	number := iban.ReplaceAllString(strings.ReplaceAll(pr.AccountNumber, " ", ""), "$1")
	if parts := accountWithDashes.FindStringSubmatch(number); parts != nil {
		number = parts[1] + strings.Repeat("0", 13-len(parts[2])) + parts[2] + parts[3]
	}
	if !accountDigits.MatchString(number) {
		return ErrRecipientAccount
	}
	pr.AccountNumber = number
	return nil
}

func (s *PaymentRecipientService) Create(pr *model.PaymentRecipient) error {
	if err := checkRecipient(pr); err != nil {
		return err
	}
	return s.repo.Create(pr)
}

func (s *PaymentRecipientService) ListByClient(clientID uint64) ([]model.PaymentRecipient, error) {
	return s.repo.ListByClient(clientID)
}

func (s *PaymentRecipientService) GetByID(id uint64) (*model.PaymentRecipient, error) {
	pr, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPaymentRecipientNotFound
		}
		return nil, err
	}
	return pr, nil
}

func (s *PaymentRecipientService) Update(id uint64, recipientName, accountNumber *string) (*model.PaymentRecipient, error) {
	pr, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPaymentRecipientNotFound
		}
		return nil, err
	}
	if recipientName != nil {
		pr.RecipientName = *recipientName
	}
	if accountNumber != nil {
		pr.AccountNumber = *accountNumber
	}
	if err := checkRecipient(pr); err != nil {
		return nil, err
	}
	if err := s.repo.Update(pr); err != nil {
		return nil, err
	}
	return pr, nil
}

func (s *PaymentRecipientService) Delete(id uint64) error {
	// repository.Delete returns nil + RowsAffected=0 when the row is
	// absent; surface a typed not-found so the gateway returns 404
	// instead of 200/Empty.
	ok, err := s.repo.DeleteIfExists(id)
	if err != nil {
		return err
	}
	if !ok {
		return ErrPaymentRecipientNotFound
	}
	return nil
}
