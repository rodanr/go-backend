package bootstrap_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/go-backend/internal/bootstrap"
	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/testutil"
)

func TestOpenAPISpecEndpointIsDevelopmentOnly(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	log := slog.New(slog.DiscardHandler)

	devCfg, err := config.LoadFrom(map[string]string{
		"APP_ENV":      "development",
		"DATABASE_URL": "postgres://app:app@localhost:5432/app?sslmode=disable",
	})
	if err != nil {
		t.Fatal(err)
	}
	devApp, err := bootstrap.New(devCfg, log, pool)
	if err != nil {
		t.Fatal(err)
	}
	devRec := httptest.NewRecorder()
	devApp.Handler().ServeHTTP(devRec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/openapi.json", nil))
	if devRec.Code != http.StatusOK || !strings.Contains(devRec.Body.String(), `"openapi"`) {
		t.Fatalf("dev /openapi.json = %d %q", devRec.Code, devRec.Body.String())
	}

	prodCfg, err := config.LoadFrom(map[string]string{
		"APP_ENV":          "production",
		"APP_ROLE":         "api",
		"DATABASE_URL":     "postgres://app:app@localhost:5432/app?sslmode=require",
		"SMTP_REQUIRE_TLS": "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	prodApp, err := bootstrap.New(prodCfg, log, pool)
	if err != nil {
		t.Fatal(err)
	}
	prodRec := httptest.NewRecorder()
	prodApp.Handler().ServeHTTP(prodRec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/openapi.json", nil))
	if prodRec.Code != http.StatusNotFound {
		t.Fatalf("production /openapi.json = %d, want 404", prodRec.Code)
	}
}
