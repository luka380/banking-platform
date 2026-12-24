package router

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/exbanka/api-gateway/docs"
)

// TestSwagger_DescribesExactlyTheRoutes: Swagger must not offer an address that does not
// exist, and every route must be in it. The comments are written by hand, so nothing else
// notices the difference.
func TestSwagger_DescribesExactlyTheRoutes(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal([]byte(docs.SwaggerInfo.ReadDoc()), &doc); err != nil {
		t.Fatal(err)
	}
	documented := map[string]bool{}
	for path, methods := range doc.Paths {
		for method := range methods {
			documented[strings.ToUpper(method)+" "+path] = true
		}
	}

	gin.SetMode(gin.TestMode)
	r := NewRouter()
	SetupV3(r, NewHandlers(Deps{OwnBankCode: "111"}))
	param := regexp.MustCompile(`:(\w+)`)
	for _, route := range r.Routes() {
		if strings.HasPrefix(route.Path, "/swagger/") {
			continue
		}
		key := route.Method + " " + param.ReplaceAllString(route.Path, "{$1}")
		if !documented[key] {
			t.Errorf("not in Swagger: %s", key)
		}
		delete(documented, key)
	}
	for key := range documented {
		t.Errorf("in Swagger, but it does not exist: %s", key)
	}
}
