package source_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/exbanka/stock-service/internal/source"
)

// fakeSettingStore is an in-memory SettingStore for testing.
type fakeSettingStore struct {
	data map[string]string
}

func newFakeSettingStore() *fakeSettingStore {
	return &fakeSettingStore{data: map[string]string{}}
}

func (f *fakeSettingStore) Get(key string) (string, error) { return f.data[key], nil }
func (f *fakeSettingStore) Set(key, value string) error    { f.data[key] = value; return nil }

func TestSimulatorClient_RegistersWhenKeyMissing(t *testing.T) {
	registered := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/banks/register":
			require.Equal(t, "POST", r.Method)
			registered = true
			_, _ = w.Write([]byte(`{"data":{"id":1,"name":"ExBanka","api_key":"ms_testkey"}}`))
		default:
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer server.Close()

	store := newFakeSettingStore()
	c := source.NewSimulatorClient(server.URL, "ExBanka", store)
	require.NoError(t, c.EnsureRegistered())
	require.True(t, registered, "expected POST /api/banks/register to be called")
	require.Equal(t, "ms_testkey", store.data["market_simulator_api_key"])
}

func TestSimulatorClient_ReusesStoredKey(t *testing.T) {
	validated := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/banks/me" {
			validated = true
			require.Equal(t, "ms_existing", r.Header.Get("X-API-Key"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"id": 1, "name": "ExBanka"},
			})
			return
		}
		http.Error(w, "unexpected", http.StatusInternalServerError)
	}))
	defer server.Close()

	store := newFakeSettingStore()
	store.data["market_simulator_api_key"] = "ms_existing"
	c := source.NewSimulatorClient(server.URL, "ExBanka", store)
	require.NoError(t, c.EnsureRegistered())
	require.True(t, validated, "expected GET /api/banks/me to be called")
}

func TestSimulatorClient_ReRegistersOnInvalidKey(t *testing.T) {
	registered := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/banks/me":
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		case "/api/banks/register":
			registered = true
			_, _ = w.Write([]byte(`{"data":{"id":1,"name":"ExBanka","api_key":"ms_new"}}`))
		default:
			http.Error(w, "unexpected", http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	store := newFakeSettingStore()
	store.data["market_simulator_api_key"] = "ms_stale"
	c := source.NewSimulatorClient(server.URL, "ExBanka", store)
	require.NoError(t, c.EnsureRegistered())
	require.True(t, registered, "expected re-registration after 401")
	require.Equal(t, "ms_new", store.data["market_simulator_api_key"])
}

func TestSimulatorClient_DoRetriesOn401(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/banks/me":
			_, _ = w.Write([]byte(`{"data":{"id":1,"name":"ExBanka"}}`))
		case "/api/banks/register":
			_, _ = w.Write([]byte(`{"data":{"id":1,"name":"ExBanka","api_key":"ms_refreshed"}}`))
		case "/api/market/stocks":
			calls++
			if calls == 1 {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			require.Equal(t, "ms_refreshed", r.Header.Get("X-API-Key"))
			_, _ = w.Write([]byte(`{"data":[],"pagination":{"page":1,"per_page":20,"total":0}}`))
		default:
			http.Error(w, "unexpected", http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	store := newFakeSettingStore()
	store.data["market_simulator_api_key"] = "ms_stale"
	c := source.NewSimulatorClient(server.URL, "ExBanka", store)
	require.NoError(t, c.EnsureRegistered())

	req, _ := http.NewRequest("GET", c.URL("/api/market/stocks"), nil)
	resp, err := c.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, 2, calls, "expected first call to 401, second to succeed")
}

const testAdminKey = "test-admin-key"

// newAdminKeyServer imitates the simulator's registration route: the key of a new
// bank is returned only here, and only to a request with the operator's key.
func newAdminKeyServer(t *testing.T, seen *[]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values, sent := r.Header["X-Admin-Key"]
		switch r.URL.Path {
		case "/api/banks/register":
			*seen = append(*seen, values...)
			if len(values) != 1 || values[0] != testAdminKey {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"missing or invalid X-Admin-Key header"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"id":1,"name":"ExBanka","api_key":"ms_new","created_at":"2026-01-15T10:00:00Z"}}`))
		case "/api/banks/me":
			if sent {
				t.Error("the admin key must be sent only with the registration")
			}
			if r.Header.Get("X-API-Key") != "ms_new" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"data":{"id":1,"name":"ExBanka","created_at":"2026-01-15T10:00:00Z"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestSimulatorClient_Register_SendsAdminKeyAndStoresAPIKey(t *testing.T) {
	var seen []string
	server := newAdminKeyServer(t, &seen)
	store := newFakeSettingStore()

	require.NoError(t, source.NewSimulatorClient(server.URL, "ExBanka", store).WithAdminKey(testAdminKey).EnsureRegistered())
	require.Equal(t, []string{testAdminKey}, seen)
	require.Equal(t, "ms_new", store.data["market_simulator_api_key"])

	// After a restart the stored key is used and no admin key is needed.
	require.NoError(t, source.NewSimulatorClient(server.URL, "ExBanka", store).EnsureRegistered())
	require.Len(t, seen, 1, "must not register again")
}

func TestSimulatorClient_Register_Refused(t *testing.T) {
	for name, tc := range map[string]struct{ key, want string }{
		"no admin key":    {"", "MARKET_SIMULATOR_ADMIN_KEY is not set"},
		"wrong admin key": {"wrong-key", "MARKET_SIMULATOR_ADMIN_KEY does not match"},
	} {
		t.Run(name, func(t *testing.T) {
			var seen []string
			server := newAdminKeyServer(t, &seen)
			store := newFakeSettingStore()

			err := source.NewSimulatorClient(server.URL, "ExBanka", store).WithAdminKey(tc.key).EnsureRegistered()
			require.ErrorContains(t, err, tc.want)
			require.ErrorContains(t, err, "401")
			require.Empty(t, store.data)
			if tc.key == "" {
				require.Empty(t, seen, "the header must be left out when no key is set")
			} else {
				require.NotContains(t, err.Error(), tc.key)
			}
		})
	}
}

// A key is shown only once, so a simulator that is briefly unavailable must not
// make the client replace a key that may still be valid.
func TestSimulatorClient_KeepsStoredKeyWhenCheckFails(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "/api/banks/me", r.URL.Path)
			w.WriteHeader(status)
		}))
		store := newFakeSettingStore()
		store.data["market_simulator_api_key"] = "ms_existing"
		require.Error(t, source.NewSimulatorClient(server.URL, "ExBanka", store).EnsureRegistered())
		require.Equal(t, "ms_existing", store.data["market_simulator_api_key"])
		server.Close()
	}
}

type brokenSettingStore struct{ getErr, setErr error }

func (b brokenSettingStore) Get(string) (string, error) { return "", b.getErr }
func (b brokenSettingStore) Set(string, string) error   { return b.setErr }

func TestSimulatorClient_SettingStoreErrors(t *testing.T) {
	var seen []string
	server := newAdminKeyServer(t, &seen)
	register := func(store source.SettingStore) error {
		return source.NewSimulatorClient(server.URL, "ExBanka", store).WithAdminKey(testAdminKey).EnsureRegistered()
	}

	require.ErrorContains(t, register(brokenSettingStore{getErr: errors.New("db down")}), "db down")
	require.Empty(t, seen, "must not register while it is unknown whether a key is stored")

	require.NoError(t, register(brokenSettingStore{getErr: gorm.ErrRecordNotFound}), "no stored key yet")
	require.ErrorContains(t, register(brokenSettingStore{setErr: errors.New("db full")}), "store API key")
}
