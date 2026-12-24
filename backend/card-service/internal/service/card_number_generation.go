package service

import (
	"crypto/rand"
	"fmt"
	"math/big"
)

// Card number lengths per brand (total digits including check digit)
var brandCardLengths = map[string]int{
	"visa":       16,
	"mastercard": 16,
	"dinacard":   16,
	"amex":       15,
}

// IIN prefixes per brand (static brands)
var brandPrefixes = map[string]string{
	"visa":     "4",
	"dinacard": "9891",
}

// amexPrefixes contains the valid IIN prefixes for American Express cards.
var amexPrefixes = []string{"34", "37"}

// mastercardPrefixMin and mastercardPrefixMax define the range of IIN prefixes for Mastercard (51-55).
const (
	mastercardPrefixMin = 51
	mastercardPrefixMax = 55
)

func GenerateCardNumber(brand string) string {
	var prefix string
	switch brand {
	case "mastercard":
		prefix = fmt.Sprintf("%d", mastercardPrefixMin+randomInt(mastercardPrefixMax-mastercardPrefixMin+1))
	case "amex":
		prefix = amexPrefixes[randomInt(len(amexPrefixes))]
	default:
		prefix = brandPrefixes[brand]
		if prefix == "" {
			prefix = "4" // default to visa-like
		}
	}

	totalLength := brandCardLengths[brand]
	if totalLength == 0 {
		totalLength = 16 // default
	}

	// Fill remaining digits (leaving last for check digit)
	remaining := totalLength - 1 - len(prefix)
	middle := fmt.Sprintf("%0*d", remaining, randomInt(pow10(remaining)))
	partial := prefix + middle
	// Compute Luhn check digit
	check := luhnCheckDigit(partial)
	return fmt.Sprintf("%s%d", partial, check)
}

func LuhnCheck(number string) bool {
	sum := 0
	nDigits := len(number)
	parity := nDigits % 2
	for i, c := range number {
		d := int(c - '0')
		if i%2 == parity {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

func luhnCheckDigit(partial string) int {
	sum := 0
	parity := (len(partial) + 1) % 2
	for i, c := range partial {
		d := int(c - '0')
		if i%2 == parity {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return (10 - (sum % 10)) % 10
}

func MaskCardNumber(full string) string {
	if len(full) < 8 {
		return full
	}
	return full[:4] + "********" + full[len(full)-4:]
}

func GenerateCVV() string {
	return fmt.Sprintf("%03d", randomInt(1000))
}

// randomInt returns a number from 0 to max-1 that nobody can guess.
func randomInt(max int) int {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		panic("no random numbers: " + err.Error()) // never happens on the systems we run on
	}
	return int(n.Int64())
}

func pow10(n int) int {
	result := 1
	for i := 0; i < n; i++ {
		result *= 10
	}
	return result
}
