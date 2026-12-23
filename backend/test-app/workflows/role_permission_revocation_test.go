//go:build integration

package workflows

import (
	"strconv"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/helpers"
)

// TestRoleRevocation_AdminUpdatesRolePerms_AgentMustReauth asserts that
// changing a role's permission set forces every employee currently holding the
// role to re-authenticate. We log in as an Agent (which has clients.read by
// default), confirm the agent can list clients, then strip clients.read from
// the EmployeeAgent role via PUT /api/v3/roles/<id>/permissions. The agent's
// next call to a clients.read endpoint must return 401 with the "access token
// has been revoked" message because their iat predates the revocation epoch.
//
// We restore the original permission set at the end so other tests using the
// EmployeeAgent role aren't affected.
func TestRoleRevocation_AdminUpdatesRolePerms_AgentMustReauth(t *testing.T) {
	// NOT t.Parallel() — this test mutates a shared role and would race with
	// any other test that depends on the EmployeeAgent permission set.

	adminC := loginAsAdmin(t)
	_, agentC, _ := setupAgentEmployee(t, adminC)

	// Sanity: agent can list clients (clients.read is in EmployeeAgent default).
	preResp, err := agentC.GET("/api/v3/clients?page=1&page_size=1")
	if err != nil {
		t.Fatalf("pre-revoke list: %v", err)
	}
	helpers.RequireStatus(t, preResp, 200)

	// Find the EmployeeAgent role ID.
	rolesResp, err := adminC.GET("/api/v3/roles")
	if err != nil {
		t.Fatalf("list roles: %v", err)
	}
	helpers.RequireStatus(t, rolesResp, 200)
	roles, _ := rolesResp.Body["roles"].([]interface{})
	var agentRoleID int
	var originalPerms []interface{}
	for _, r := range roles {
		m, _ := r.(map[string]interface{})
		if m["name"] == "EmployeeAgent" {
			agentRoleID = int(m["id"].(float64))
			originalPerms, _ = m["permissions"].([]interface{})
			break
		}
	}
	if agentRoleID == 0 || len(originalPerms) == 0 {
		t.Fatal("EmployeeAgent role or its permissions not found")
	}

	t.Cleanup(func() {
		// Put back exactly what the role had, even if the test fails partway through.
		resp, err := adminC.PUT("/api/v3/roles/"+strconv.Itoa(agentRoleID)+"/permissions", map[string]interface{}{
			"permission_codes": originalPerms,
		})
		if err != nil || resp.StatusCode != 200 {
			t.Errorf("restore EmployeeAgent permissions: err=%v resp=%v", err, resp)
		}
	})

	// Token issue time and revocation time are whole seconds, and only a token from
	// an earlier second is revoked. Without this pause the login above and the role
	// change below can fall in the same second.
	time.Sleep(1100 * time.Millisecond)

	// Strip clients.read by replacing the perm set with one that only keeps a
	// harmless permission (securities.read). The empty list could be rejected
	// or behave specially, so we keep one permission.
	updResp, err := adminC.PUT("/api/v3/roles/"+strconv.Itoa(agentRoleID)+"/permissions", map[string]interface{}{
		"permission_codes": []string{"securities.read.holdings_all"},
	})
	if err != nil {
		t.Fatalf("update perms: %v", err)
	}
	helpers.RequireStatus(t, updResp, 200)

	// Give Kafka + consumer a moment. 2s is the budget; if it's flaky, bump
	// once to 4s and stop.
	time.Sleep(2 * time.Second)

	// Now the agent's existing access token is older than the revocation
	// epoch. Their next call to a permission-gated endpoint must return 401.
	postResp, err := agentC.GET("/api/v3/clients?page=1&page_size=1")
	if err != nil {
		t.Fatalf("post-revoke list: %v", err)
	}
	if postResp.StatusCode != 401 {
		t.Errorf("expected 401 after role-perm change, got %d body=%v", postResp.StatusCode, postResp.Body)
	}
}
