//go:build integration

package workflows

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// stock-service dies after it stored a change of a fund together with its event, and before Kafka got
// the event. After the restart the event is published.
func TestOutbox_KillBeforeDrainerPublishes(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	name := fmt.Sprintf("Outbox %d", time.Now().UnixNano())

	fund := (&trader{APIClient: b.admin}).call(t, "POST", "/api/v3/investment-funds", map[string]interface{}{"name": name, "minimum_contribution_rsd": "0"}, 201)["fund"].(map[string]interface{})
	id := jsonInt(fund["id"])
	name += " changed"

	kafka := containerOf("kafka")
	paused := true
	dockerMust(t, "pause", kafka)
	resume := func() {
		if paused {
			paused = false
			dockerMust(t, "unpause", kafka)
		}
	}
	t.Cleanup(resume)
	changed := make(chan struct{})
	go func() {
		defer close(changed)
		_, _ = b.admin.PUT(fmt.Sprintf("/api/v3/investment-funds/%d", id), map[string]interface{}{"name": name})
	}()
	event := func(columns string) string {
		return dbQuery(t, "stock-db", "stockdb", fmt.Sprintf(
			"SELECT %s FROM outbox_events WHERE topic = 'stock.fund-updated' AND convert_from(payload, 'UTF8') LIKE '%%\"fund_id\":%d,%%'", columns, id))
	}
	eventually(t, 30*time.Second, func() string {
		if event("count(*)") != "1" {
			return "the event is not stored"
		}
		return ""
	})
	killService(t, "stock-service")
	<-changed
	if event("published_at IS NULL") != "t" {
		t.Fatal("the event was published before the crash")
	}
	resume()
	startService(t, "stock-service")

	eventually(t, 90*time.Second, func() string {
		if event("published_at IS NULL") != "f" {
			return "the event is still not published: " + event("attempt || ' ' || last_error")
		}
		return ""
	})
	messages := containerTopic(kafka, "stock.fund-updated")
	if n := strings.Count(string(messages), fmt.Sprintf(`"fund_id":%d,`, id)); n != 1 {
		t.Errorf("the event is %d times in Kafka, want once", n)
	}
	eventually(t, 60*time.Second, func() string {
		resp, err := b.admin.GET(fmt.Sprintf("/api/v3/investment-funds/%d", id))
		if err != nil || resp.StatusCode != 200 {
			return "stock-service is not back"
		}
		// The gateway has a connection for each group of its routes.
		if resp, err := b.admin.GET("/api/v3/stock-exchanges/testing-mode"); err != nil || resp.StatusCode != 200 {
			return "stock-service is not back"
		}
		if got := resp.Body["fund"].(map[string]interface{})["name"]; got != name {
			return fmt.Sprintf("the fund is called %v, want %s", got, name)
		}
		return ""
	})
}
