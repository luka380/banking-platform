package source

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"gorm.io/gorm"
)

const settingKeyAPIKey = "market_simulator_api_key"

// errKeyRejected means that the simulator does not know the stored API key.
var errKeyRejected = errors.New("API key rejected")

// SettingStore is a tiny interface over system_settings so tests can mock it.
// stock-service's SystemSettingRepository will satisfy this via an adapter.
type SettingStore interface {
	Get(key string) (string, error)
	Set(key, value string) error
}

// SimulatorClient handles auth + HTTP against Market-Simulator.
type SimulatorClient struct {
	baseURL  string
	bankName string
	store    SettingStore
	http     *http.Client
	apiKey   string
	adminKey string
}

// NewSimulatorClient creates a new SimulatorClient. EnsureRegistered must be
// called before any authenticated requests are made.
func NewSimulatorClient(baseURL, bankName string, store SettingStore) *SimulatorClient {
	return &SimulatorClient{
		baseURL:  baseURL,
		bankName: bankName,
		store:    store,
		http:     &http.Client{Timeout: 10 * time.Second},
	}
}

// WithAdminKey sets the simulator operator's key, which registering a bank
// requires. It is sent only with the registration and must never be logged.
func (c *SimulatorClient) WithAdminKey(key string) *SimulatorClient {
	c.adminKey = key
	return c
}

// EnsureRegistered either validates the stored API key or registers a new bank.
// After a successful call, the client's apiKey field is populated and ready for use.
//
// The simulator shows a key only once, so a stored key is given up only when the
// simulator rejects it, not when the check itself fails.
func (c *SimulatorClient) EnsureRegistered() error {
	existing, err := c.store.Get(settingKeyAPIKey)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("read stored API key: %w", err)
	}
	if existing == "" {
		return c.register()
	}
	c.apiKey = existing
	if err := c.validate(); !errors.Is(err, errKeyRejected) {
		return err
	}
	return c.register()
}

// validate checks the stored API key against GET /api/banks/me.
func (c *SimulatorClient) validate() error {
	req, err := http.NewRequest("GET", c.baseURL+"/api/banks/me", nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", c.apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("validate: %w", errKeyRejected)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("validate: status %d", resp.StatusCode)
	}
	return nil
}

// register calls POST /api/banks/register to obtain a fresh API key and
// persists it via the SettingStore.
func (c *SimulatorClient) register() error {
	body, _ := json.Marshal(map[string]string{"name": c.bankName})
	req, err := http.NewRequest("POST", c.baseURL+"/api/banks/register", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.adminKey != "" {
		req.Header.Set("X-Admin-Key", c.adminKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		hint := "MARKET_SIMULATOR_ADMIN_KEY is not set"
		if c.adminKey != "" {
			hint = "MARKET_SIMULATOR_ADMIN_KEY does not match the simulator's ADMIN_API_KEY"
		}
		return fmt.Errorf("register: refused by the simulator with status %d: %s", resp.StatusCode, hint)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("register: status %d body %s", resp.StatusCode, string(b))
	}
	var parsed struct {
		Data struct {
			APIKey string `json:"api_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &parsed); err != nil {
		return fmt.Errorf("register: decode: %w", err)
	}
	if parsed.Data.APIKey == "" {
		return fmt.Errorf("register: empty api_key in response")
	}
	c.apiKey = parsed.Data.APIKey
	if err := c.store.Set(settingKeyAPIKey, c.apiKey); err != nil {
		return fmt.Errorf("register: store API key: %w", err)
	}
	return nil
}

// Do performs an authenticated HTTP request against Market-Simulator.
// It sets the X-API-Key header automatically and retries once on 401 by
// re-registering and replaying the request with a cloned copy.
func (c *SimulatorClient) Do(req *http.Request) (*http.Response, error) {
	req.Header.Set("X-API-Key", c.apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		_ = resp.Body.Close()
		if err := c.register(); err != nil {
			return nil, err
		}
		// Clone the request for replay — http.Request is not safe to reuse after
		// the body has been consumed or the response read.
		replay := req.Clone(req.Context())
		replay.Header.Set("X-API-Key", c.apiKey)
		return c.http.Do(replay)
	}
	return resp, nil
}

// URL builds an absolute URL against the simulator base URL.
func (c *SimulatorClient) URL(path string) string { return c.baseURL + path }
