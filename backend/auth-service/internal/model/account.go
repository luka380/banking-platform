package model

import (
	"time"

	"github.com/exbanka/contract/identity"
)

const (
	AccountStatusPending  = "pending"
	AccountStatusActive   = "active"
	AccountStatusDisabled = "disabled"
)

const (
	PrincipalTypeEmployee = "employee"
	PrincipalTypeClient   = "client"
)

type Account struct {
	ID            int64  `gorm:"primaryKey;autoIncrement"`
	Email         string `gorm:"uniqueIndex;not null"`
	PasswordHash  string `gorm:"not null;default:''"`
	Status        string `gorm:"size:20;not null;default:'pending'"`
	PrincipalType string `gorm:"size:20;not null"`
	PrincipalID   int64  `gorm:"not null"`
	MFAEnabled    bool   `gorm:"default:false"`
	CreatedAt     time.Time
}

// User names the person this login belongs to.
func (a *Account) User() identity.Caller {
	return identity.Caller{PrincipalType: a.PrincipalType, PrincipalID: a.PrincipalID}
}
