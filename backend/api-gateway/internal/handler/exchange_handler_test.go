// api-gateway/internal/handler/exchange_handler_test.go
package handler_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	exchangepb "github.com/exbanka/contract/exchangepb"
	transactionpb "github.com/exbanka/contract/transactionpb"

	"github.com/exbanka/api-gateway/internal/handler"
)

func exchangeRouter(h *handler.ExchangeHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/rates", h.ListExchangeRates)
	r.GET("/rates/:from/:to", h.GetExchangeRate)
	r.POST("/calculate", h.CalculateExchange)
	return r
}

func TestExchange_ListRates(t *testing.T) {
	ex := &stubExchangeClient{
		listFn: func(_ *exchangepb.ListRatesRequest) (*exchangepb.ListRatesResponse, error) {
			return &exchangepb.ListRatesResponse{
				Rates: []*exchangepb.RateResponse{{FromCurrency: "EUR", ToCurrency: "RSD", BuyRate: "117.0", SellRate: "118.0"}},
			}, nil
		},
	}
	h := handler.NewExchangeHandler(ex, &stubFeeClient{})
	r := exchangeRouter(h)
	req := httptest.NewRequest("GET", "/rates", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"from_currency":"EUR"`)
}

func TestExchange_ListRates_GRPCError(t *testing.T) {
	ex := &stubExchangeClient{
		listFn: func(_ *exchangepb.ListRatesRequest) (*exchangepb.ListRatesResponse, error) {
			return nil, status.Error(codes.Internal, "x")
		},
	}
	h := handler.NewExchangeHandler(ex, &stubFeeClient{})
	r := exchangeRouter(h)
	req := httptest.NewRequest("GET", "/rates", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestExchange_GetRate_UpperCases(t *testing.T) {
	ex := &stubExchangeClient{
		getFn: func(req *exchangepb.GetRateRequest) (*exchangepb.RateResponse, error) {
			require.Equal(t, "EUR", req.FromCurrency)
			require.Equal(t, "RSD", req.ToCurrency)
			return &exchangepb.RateResponse{FromCurrency: "EUR", ToCurrency: "RSD"}, nil
		},
	}
	h := handler.NewExchangeHandler(ex, &stubFeeClient{})
	r := exchangeRouter(h)
	req := httptest.NewRequest("GET", "/rates/eur/rsd", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestExchange_GetRate_NotFound(t *testing.T) {
	ex := &stubExchangeClient{
		getFn: func(_ *exchangepb.GetRateRequest) (*exchangepb.RateResponse, error) {
			return nil, status.Error(codes.NotFound, "no rate")
		},
	}
	h := handler.NewExchangeHandler(ex, &stubFeeClient{})
	r := exchangeRouter(h)
	req := httptest.NewRequest("GET", "/rates/aaa/bbb", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
}

// The calculator shows what a transfer costs and brings.
func TestExchange_Calculate_Success(t *testing.T) {
	ex := &stubExchangeClient{
		convertFn: func(req *exchangepb.ConvertRequest) (*exchangepb.ConvertResponse, error) {
			require.Equal(t, "EUR", req.FromCurrency)
			require.Equal(t, "USD", req.ToCurrency)
			require.False(t, req.ClientBuys)
			return &exchangepb.ConvertResponse{ConvertedAmount: "115", EffectiveRate: "1.15"}, nil
		},
	}
	fees := &stubFeeClient{calculateFn: func(req *transactionpb.CalculateFeeRequest) (*transactionpb.CalculateFeeResponse, error) {
		require.Equal(t, "transfer 100.0000 EUR", req.TransactionType+" "+req.Amount+" "+req.CurrencyCode)
		return &transactionpb.CalculateFeeResponse{TotalFee: "5.1000"}, nil
	}}
	r := exchangeRouter(handler.NewExchangeHandler(ex, fees))
	body := `{"fromCurrency":"EUR","toCurrency":"USD","amount":"100"}`
	req := httptest.NewRequest("POST", "/calculate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"from_currency":"EUR","to_currency":"USD","input_amount":"100.0000","converted_amount":"115",
		"commission":"5.1000","commission_rate":"0.051","effective_rate":"1.15"}`, rec.Body.String())
}

func TestExchange_Calculate_BadJSON(t *testing.T) {
	h := handler.NewExchangeHandler(&stubExchangeClient{}, &stubFeeClient{})
	r := exchangeRouter(h)
	req := httptest.NewRequest("POST", "/calculate", strings.NewReader(`{`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestExchange_Calculate_NegativeAmount(t *testing.T) {
	h := handler.NewExchangeHandler(&stubExchangeClient{}, &stubFeeClient{})
	r := exchangeRouter(h)
	body := `{"fromCurrency":"EUR","toCurrency":"USD","amount":"-100"}`
	req := httptest.NewRequest("POST", "/calculate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "amount must be a positive number")
}

func TestExchange_Calculate_BadAmountFormat(t *testing.T) {
	h := handler.NewExchangeHandler(&stubExchangeClient{}, &stubFeeClient{})
	r := exchangeRouter(h)
	body := `{"fromCurrency":"EUR","toCurrency":"USD","amount":"abc"}`
	req := httptest.NewRequest("POST", "/calculate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestExchange_Calculate_UnsupportedFrom(t *testing.T) {
	h := handler.NewExchangeHandler(&stubExchangeClient{}, &stubFeeClient{})
	r := exchangeRouter(h)
	body := `{"fromCurrency":"XYZ","toCurrency":"USD","amount":"100"}`
	req := httptest.NewRequest("POST", "/calculate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "unsupported fromCurrency")
}

func TestExchange_Calculate_UnsupportedTo(t *testing.T) {
	h := handler.NewExchangeHandler(&stubExchangeClient{}, &stubFeeClient{})
	r := exchangeRouter(h)
	body := `{"fromCurrency":"EUR","toCurrency":"XYZ","amount":"100"}`
	req := httptest.NewRequest("POST", "/calculate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "unsupported toCurrency")
}

func TestExchange_Calculate_GRPCError(t *testing.T) {
	ex := &stubExchangeClient{
		convertFn: func(*exchangepb.ConvertRequest) (*exchangepb.ConvertResponse, error) {
			return nil, status.Error(codes.Internal, "down")
		},
	}
	h := handler.NewExchangeHandler(ex, &stubFeeClient{})
	r := exchangeRouter(h)
	body := `{"fromCurrency":"EUR","toCurrency":"USD","amount":"100"}`
	req := httptest.NewRequest("POST", "/calculate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}
